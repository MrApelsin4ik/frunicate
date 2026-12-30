//! Windows screen capture.
//!
//! GDI `BitBlt` into a 32-bit top-down DIB. That works on every Windows version
//! without driver assumptions; DXGI Desktop Duplication is faster and will be
//! the next step, but it fails on some adapters and remote sessions, so GDI
//! stays as the fallback either way.

use std::mem::{size_of, zeroed};

use windows_sys::Win32::Graphics::Gdi::{
    BitBlt, CreateCompatibleBitmap, CreateCompatibleDC, DeleteDC, DeleteObject, GetDC, GetDIBits,
    ReleaseDC, SelectObject, BITMAPINFO, BITMAPINFOHEADER, BI_RGB, DIB_RGB_COLORS, HGDIOBJ,
    SRCCOPY,
};
use windows_sys::Win32::UI::WindowsAndMessaging::{GetSystemMetrics, SM_CXSCREEN, SM_CYSCREEN};

use super::{pixels_to_rgba, CaptureError, Frame, ScreenCapturer, ScreenSize};

pub struct WindowsCapturer {
    size: ScreenSize,
}

impl WindowsCapturer {
    pub fn new() -> Result<Self, CaptureError> {
        // SAFETY: GetSystemMetrics has no preconditions.
        let (width, height) =
            unsafe { (GetSystemMetrics(SM_CXSCREEN), GetSystemMetrics(SM_CYSCREEN)) };
        if width <= 0 || height <= 0 {
            return Err(CaptureError::Failed(
                "Windows сообщил нулевой размер экрана".to_string(),
            ));
        }
        Ok(Self {
            size: ScreenSize::new(width as u32, height as u32),
        })
    }
}

impl ScreenCapturer for WindowsCapturer {
    fn size(&mut self) -> Result<ScreenSize, CaptureError> {
        Ok(self.size)
    }

    fn capture(&mut self) -> Result<Frame, CaptureError> {
        let width = self.size.width as i32;
        let height = self.size.height as i32;

        // SAFETY: every handle created here is released before returning; the
        // DIB buffer is sized from the same width/height that GDI is given.
        unsafe {
            let screen = GetDC(std::ptr::null_mut());
            if screen.is_null() {
                return Err(CaptureError::Failed("GetDC вернул NULL".to_string()));
            }
            let memory = CreateCompatibleDC(screen);
            if memory.is_null() {
                ReleaseDC(std::ptr::null_mut(), screen);
                return Err(CaptureError::Failed(
                    "CreateCompatibleDC вернул NULL".to_string(),
                ));
            }
            let bitmap = CreateCompatibleBitmap(screen, width, height);
            if bitmap.is_null() {
                DeleteDC(memory);
                ReleaseDC(std::ptr::null_mut(), screen);
                return Err(CaptureError::Failed(
                    "CreateCompatibleBitmap вернул NULL".to_string(),
                ));
            }
            let previous: HGDIOBJ = SelectObject(memory, bitmap);

            let copied = BitBlt(memory, 0, 0, width, height, screen, 0, 0, SRCCOPY);

            // A negative height asks for a top-down DIB, which is the order the
            // encoder wants; BGRA in memory matches the 32bpp mask layout.
            let mut info: BITMAPINFO = zeroed();
            info.bmiHeader = BITMAPINFOHEADER {
                biSize: size_of::<BITMAPINFOHEADER>() as u32,
                biWidth: width,
                biHeight: -height,
                biPlanes: 1,
                biBitCount: 32,
                biCompression: BI_RGB as u32,
                ..zeroed()
            };
            let mut pixels = vec![0u8; width as usize * height as usize * 4];
            let lines = if copied != 0 {
                GetDIBits(
                    memory,
                    bitmap,
                    0,
                    height as u32,
                    pixels.as_mut_ptr().cast(),
                    &mut info,
                    DIB_RGB_COLORS,
                )
            } else {
                0
            };

            SelectObject(memory, previous);
            DeleteObject(bitmap);
            DeleteDC(memory);
            ReleaseDC(std::ptr::null_mut(), screen);

            if copied == 0 || lines == 0 {
                return Err(CaptureError::Failed(
                    "BitBlt/GetDIBits не вернули кадр".to_string(),
                ));
            }
            let rgba = pixels_to_rgba(
                &pixels,
                width as usize * 4,
                self.size.width,
                self.size.height,
                32,
                0xff0000,
                0x00ff00,
                0x0000ff,
            );
            Ok(Frame {
                width: self.size.width,
                height: self.size.height,
                rgba,
            })
        }
    }
}
