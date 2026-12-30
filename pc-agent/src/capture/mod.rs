//! Screen capture for the managed side of a remote session.
//!
//! A frame is always RGBA8, tightly packed: encoders and WebRTC both want a
//! predictable layout, and the platform-specific padding (`bytes_per_line` is
//! usually wider than `width * 4`) is removed here so no caller has to know
//! about it.

use std::fmt;

pub use super::input::ScreenSize;

#[derive(Clone, PartialEq, Eq)]
pub struct Frame {
    pub width: u32,
    pub height: u32,
    /// RGBA8, `width * height * 4` bytes.
    pub rgba: Vec<u8>,
}

impl fmt::Debug for Frame {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        f.debug_struct("Frame")
            .field("width", &self.width)
            .field("height", &self.height)
            .field("bytes", &self.rgba.len())
            .finish()
    }
}

pub trait ScreenCapturer {
    fn size(&mut self) -> Result<ScreenSize, CaptureError>;
    /// Captures one frame of the whole screen.
    fn capture(&mut self) -> Result<Frame, CaptureError>;
}

#[derive(Debug)]
pub enum CaptureError {
    Unsupported(String),
    Failed(String),
}

impl fmt::Display for CaptureError {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        match self {
            CaptureError::Unsupported(reason) => {
                write!(f, "захват экрана недоступен: {reason}")
            }
            CaptureError::Failed(reason) => write!(f, "захват экрана не удался: {reason}"),
        }
    }
}

impl std::error::Error for CaptureError {}

/// Converts a packed X11/GDI pixel buffer to tightly packed RGBA8.
///
/// Channel positions come from the masks instead of being assumed, so the same
/// conversion covers 16/24/32-bit visuals and the reversed byte order.
pub fn pixels_to_rgba(
    data: &[u8],
    bytes_per_line: usize,
    width: u32,
    height: u32,
    bits_per_pixel: u32,
    red_mask: u64,
    green_mask: u64,
    blue_mask: u64,
) -> Vec<u8> {
    let mut out = vec![0u8; width as usize * height as usize * 4];
    if width == 0 || height == 0 || bits_per_pixel == 0 {
        return out;
    }
    let bytes_per_pixel = (bits_per_pixel as usize).div_ceil(8);
    let read = |x: u32, y: u32| -> u64 {
        let offset = y as usize * bytes_per_line + x as usize * bytes_per_pixel;
        let mut value: u64 = 0;
        for i in 0..bytes_per_pixel {
            let byte = data.get(offset + i).copied().unwrap_or(0);
            // Little-endian: the first stored byte is the least significant.
            value |= (byte as u64) << (8 * i);
        }
        value
    };
    for y in 0..height {
        for x in 0..width {
            let value = read(x, y);
            let index = ((y * width + x) * 4) as usize;
            out[index] = channel(value, red_mask);
            out[index + 1] = channel(value, green_mask);
            out[index + 2] = channel(value, blue_mask);
            out[index + 3] = 255;
        }
    }
    out
}

/// Extracts one channel and scales it to 0..=255. A channel with no mask bits
/// reads as zero instead of dividing by zero.
fn channel(value: u64, mask: u64) -> u8 {
    if mask == 0 {
        return 0;
    }
    let shift = mask.trailing_zeros();
    let max = mask >> shift;
    let raw = (value & mask) >> shift;
    ((raw * 255 + max / 2) / max) as u8
}

#[cfg(windows)]
pub mod win;
#[cfg(unix)]
pub mod x11;

#[cfg(unix)]
pub fn capturer() -> Result<Box<dyn ScreenCapturer>, CaptureError> {
    // Failing here is deliberate: under Wayland the X11 root window is empty,
    // so capture would "succeed" with black frames and look like a broken
    // session. The portal/pipewire path is not implemented yet.
    if x11::session_is_wayland() {
        return Err(CaptureError::Unsupported(
            "сессия Wayland: нужен захват через portal/pipewire, он ещё не реализован".to_string(),
        ));
    }
    Ok(Box::new(x11::X11Capturer::connect()?))
}

#[cfg(windows)]
pub fn capturer() -> Result<Box<dyn ScreenCapturer>, CaptureError> {
    Ok(Box::new(win::WindowsCapturer::new()?))
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn converts_32bpp_bgrx_with_row_padding() {
        // Two pixels per row, one padding pixel at the end of each row: red and
        // green in the first row, blue and white in the second (BGRX layout).
        let width = 2u32;
        let height = 2u32;
        let stride = 4 * 4; // 2 pixels + 2 padding pixels
        let mut data = vec![0u8; stride as usize * height as usize];
        let mut put = |x: usize, y: usize, b: u8, g: u8, r: u8| {
            let i = y * stride as usize + x * 4;
            data[i] = b;
            data[i + 1] = g;
            data[i + 2] = r;
            data[i + 3] = 0xff;
        };
        put(0, 0, 0, 0, 255);
        put(1, 0, 0, 255, 0);
        put(0, 1, 255, 0, 0);
        put(1, 1, 255, 255, 255);

        let rgba = pixels_to_rgba(
            &data,
            stride as usize,
            width,
            height,
            32,
            0xff0000,
            0xff00,
            0xff,
        );
        assert_eq!(rgba.len(), (width * height * 4) as usize);
        assert_eq!(&rgba[0..4], &[255, 0, 0, 255], "red");
        assert_eq!(&rgba[4..8], &[0, 255, 0, 255], "green");
        assert_eq!(&rgba[8..12], &[0, 0, 255, 255], "blue");
        assert_eq!(&rgba[12..16], &[255, 255, 255, 255], "white");
    }

    #[test]
    fn scales_16bpp_channels_to_full_range() {
        // 5-6-5: red is 0x1f, green 0x3f, blue 0x1f.
        let pixel: u16 = 0xffff;
        let data = pixel.to_le_bytes();
        let rgba = pixels_to_rgba(&data, 2, 1, 1, 16, 0xf800, 0x07e0, 0x001f);
        assert_eq!(&rgba[0..4], &[255, 255, 255, 255]);
    }

    #[test]
    fn zero_size_is_empty_not_a_panic() {
        assert!(pixels_to_rgba(&[], 0, 0, 0, 32, 0xff0000, 0xff00, 0xff).is_empty());
    }
}
