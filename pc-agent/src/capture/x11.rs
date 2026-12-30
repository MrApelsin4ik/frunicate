//! X11 screen capture.
//!
//! The root window is copied into a pixmap and read back from there:
//! `XGetImage` on the root itself answers `BadMatch` on some servers, while the
//! same call on a pixmap of the same depth works everywhere. `XGetImage` copies
//! by value, which is slower than the shared-memory extension; a real session
//! moves to `XShmGetImage` once the pipeline exists.
//!
//! Only a real X11 session can be captured this way. Under Wayland the X11 root
//! window is empty -- it returns black frames, not an error -- so the session
//! type is checked up front instead of streaming a black screen.

use std::ptr;
use std::sync::Arc;

use x11_dl::xlib;

use super::{pixels_to_rgba, CaptureError, Frame, ScreenCapturer, ScreenSize};

pub struct X11Capturer {
    xlib: Arc<xlib::Xlib>,
    display: *mut xlib::Display,
    root: xlib::Window,
    pixmap: xlib::Pixmap,
    gc: xlib::GC,
    depth: u32,
    size: ScreenSize,
}

// The Display pointer is used from one thread at a time by the capture loop.
unsafe impl Send for X11Capturer {}

impl X11Capturer {
    pub fn connect() -> Result<Self, CaptureError> {
        let xlib = xlib::Xlib::open()
            .map_err(|e| CaptureError::Unsupported(format!("libX11 не загрузилась: {e}")))?;

        // SAFETY: a single XOpenDisplay(NULL) means "use DISPLAY"; non-null on
        // success.
        let display = unsafe { (xlib.XOpenDisplay)(ptr::null()) };
        if display.is_null() {
            return Err(CaptureError::Unsupported(
                "нет подключения к X (DISPLAY не задан или сервер недоступен)".to_string(),
            ));
        }
        // SAFETY: the display is live; both calls only read server geometry.
        let (root, depth, width, height) = unsafe {
            let screen = (xlib.XDefaultScreen)(display);
            (
                (xlib.XDefaultRootWindow)(display),
                (xlib.XDefaultDepth)(display, screen),
                (xlib.XDisplayWidth)(display, screen),
                (xlib.XDisplayHeight)(display, screen),
            )
        };
        if width <= 0 || height <= 0 {
            return Err(CaptureError::Failed(
                "X сообщил нулевой размер экрана".to_string(),
            ));
        }
        // SAFETY: the display is live; the pixmap and GC are allocated once and
        // released in Drop, so a per-frame capture allocates nothing.
        let (pixmap, gc) = unsafe {
            let pixmap =
                (xlib.XCreatePixmap)(display, root, width as u32, height as u32, depth as u32);
            if pixmap == 0 {
                return Err(CaptureError::Failed(
                    "не удалось создать pixmap".to_string(),
                ));
            }
            let gc = (xlib.XCreateGC)(display, root, 0, ptr::null_mut());
            if gc.is_null() {
                return Err(CaptureError::Failed("не удалось создать GC".to_string()));
            }
            (pixmap, gc)
        };
        Ok(Self {
            xlib: Arc::new(xlib),
            display,
            root,
            pixmap,
            gc,
            depth: depth.max(1) as u32,
            size: ScreenSize::new(width as u32, height as u32),
        })
    }
}

impl ScreenCapturer for X11Capturer {
    fn size(&mut self) -> Result<ScreenSize, CaptureError> {
        Ok(self.size)
    }

    fn capture(&mut self) -> Result<Frame, CaptureError> {
        let width = self.size.width;
        let height = self.size.height;
        // SAFETY: the display, root, pixmap and GC are valid for the lifetime
        // of the capturer. XCopyArea snapshots the screen into the pixmap so
        // XGetImage reads a plain drawable. XGetImage allocates the image; it is
        // destroyed on every path below.
        let image = unsafe {
            (self.xlib.XCopyArea)(
                self.display,
                self.root,
                self.pixmap,
                self.gc,
                0,
                0,
                width,
                height,
                0,
                0,
            );
            (self.xlib.XGetImage)(
                self.display,
                self.pixmap,
                0,
                0,
                width,
                height,
                !0u64, // AllPlanes
                xlib::ZPixmap,
            )
        };
        if image.is_null() {
            return Err(CaptureError::Failed(
                "XGetImage вернул пустой кадр".to_string(),
            ));
        }

        // SAFETY: `image` is a valid XImage produced above; its fields describe
        // the buffer it owns.
        let frame = unsafe {
            let image_ref = &*image;
            let bytes_per_line = image_ref.bytes_per_line.max(0) as usize;
            let bits_per_pixel = image_ref.bits_per_pixel.max(0) as u32;
            let data = if image_ref.data.is_null() {
                Vec::new()
            } else {
                let len = bytes_per_line * height as usize;
                std::slice::from_raw_parts(image_ref.data as *const u8, len).to_vec()
            };
            // Some servers leave the masks empty on a pixmap image; the depth
            // still tells us the layout, so fall back to the standard one.
            let (red, green, blue) = if image_ref.red_mask != 0 {
                (
                    image_ref.red_mask,
                    image_ref.green_mask,
                    image_ref.blue_mask,
                )
            } else {
                fallback_masks(bits_per_pixel, self.depth)
            };
            let rgba = pixels_to_rgba(
                &data,
                bytes_per_line,
                width,
                height,
                bits_per_pixel,
                red,
                green,
                blue,
            );
            (self.xlib.XDestroyImage)(image);
            Frame {
                width,
                height,
                rgba,
            }
        };
        Ok(frame)
    }
}

impl Drop for X11Capturer {
    fn drop(&mut self) {
        // SAFETY: all three were created in connect() and are released once.
        unsafe {
            (self.xlib.XFreeGC)(self.display, self.gc);
            (self.xlib.XFreePixmap)(self.display, self.pixmap);
            (self.xlib.XCloseDisplay)(self.display);
        }
    }
}

/// Channel masks for the layouts X uses when it does not report them: 32 bits
/// per pixel is BGRX, 16 bits is 5-6-5.
fn fallback_masks(bits_per_pixel: u32, _depth: u32) -> (u64, u64, u64) {
    match bits_per_pixel {
        16 => (0xf800, 0x07e0, 0x001f),
        _ => (0xff0000, 0x00ff00, 0x0000ff),
    }
}

/// True when the desktop is Wayland. The X11 root window is then empty, so
/// capture has to go through the desktop portal instead.
pub fn session_is_wayland() -> bool {
    if std::env::var("XDG_SESSION_TYPE")
        .map(|t| t.eq_ignore_ascii_case("wayland"))
        .unwrap_or(false)
    {
        return true;
    }
    std::env::var("WAYLAND_DISPLAY")
        .map(|v| !v.is_empty())
        .unwrap_or(false)
}

#[cfg(test)]
mod tests {
    use super::*;

    /// Touches the live display, so it is not part of the default run.
    #[test]
    #[ignore = "captures the real screen"]
    fn captures_a_frame_matching_the_screen() {
        let mut capturer = X11Capturer::connect().expect("X11 capturer");
        let size = capturer.size().expect("size");
        let frame = capturer.capture().expect("frame");
        assert_eq!((frame.width, frame.height), (size.width, size.height));
        assert_eq!(
            frame.rgba.len(),
            (size.width * size.height * 4) as usize,
            "tightly packed RGBA"
        );
        // A real X11 desktop is not a single flat colour. Under Wayland the
        // root window is empty by design, so the content check only applies to
        // an X11 session (capturer() refuses Wayland for the same reason).
        if !session_is_wayland() {
            let first = &frame.rgba[0..4];
            assert!(
                frame.rgba.chunks_exact(4).any(|pixel| pixel != first),
                "captured frame is uniform, looks empty"
            );
        }
    }
}
