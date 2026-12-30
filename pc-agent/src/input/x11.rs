//! X11 backend.

use std::ffi::CString;
use std::ptr;
use std::sync::Arc;

use x11_dl::xlib;
use x11_dl::xtest::Xf86vmode;

use super::{InputBackend, InputError, InputEvent, Key, MouseButton, ScreenSize};

/// X11 injects through the XTest extension, which works for X11 clients and
/// XWayland. Native Wayland clients do not see these events at all: that needs
/// libei/uinput and a privileged setup, which this backend cannot assume.
pub struct X11Backend {
    // The function tables have to outlive every call, so they are kept in the
    // struct instead of being opened per event.
    xlib: Arc<xlib::Xlib>,
    xtst: Arc<Xf86vmode>,
    display: *mut xlib::Display,
}

// The Display pointer is only touched from the agent's event loop, one thread
// at a time.
unsafe impl Send for X11Backend {}

impl X11Backend {
    pub fn connect() -> Result<Self, InputError> {
        let xlib = xlib::Xlib::open()
            .map_err(|e| InputError::Unsupported(format!("libX11 не загрузилась: {e}")))?;
        let xtst = Xf86vmode::open()
            .map_err(|e| InputError::Unsupported(format!("расширение XTest недоступно: {e}")))?;

        // SAFETY: XOpenDisplay is called once with a valid null-terminated
        // pointer (NULL means "use DISPLAY"), and its result is non-null on
        // success.
        let display = unsafe { (xlib.XOpenDisplay)(ptr::null()) };
        if display.is_null() {
            return Err(InputError::Unsupported(
                "нет подключения к X (DISPLAY не задан или сервер недоступен)".to_string(),
            ));
        }
        Ok(Self {
            xlib: Arc::new(xlib),
            xtst: Arc::new(xtst),
            display,
        })
    }

    fn keycode(&self, key: Key) -> Result<u8, InputError> {
        let name = keysym_name(key);
        let cname = CString::new(name.as_str())
            .map_err(|_| InputError::Failed(format!("некорректное имя клавиши {name}")))?;
        // SAFETY: both calls take the live Display and a valid C string. A
        // keysym the current layout does not map to returns 0, which is the
        // signal for "cannot type this here" rather than an error to retry.
        let code = unsafe {
            let keysym = (self.xlib.XStringToKeysym)(cname.as_ptr());
            if keysym == 0 {
                return Err(InputError::Failed(format!(
                    "клавиша {key} отсутствует в раскладке"
                )));
            }
            (self.xlib.XKeysymToKeycode)(self.display, keysym)
        };
        if code == 0 {
            return Err(InputError::Failed(format!(
                "клавиша {key} не сопоставлена ни одному коду"
            )));
        }
        Ok(code)
    }
}

impl X11Backend {
    /// Current pointer position, used by diagnostics and by the inject-roundtrip
    /// test that proves an event really reached the server.
    pub fn pointer_position(&self) -> Result<(i32, i32), InputError> {
        // SAFETY: live display; the out-params are plain stack integers.
        unsafe {
            let root = (self.xlib.XDefaultRootWindow)(self.display);
            let mut root_x = 0;
            let mut root_y = 0;
            let mut child: xlib::Window = 0;
            let mut child_root: xlib::Window = 0;
            let mut win_x = 0;
            let mut win_y = 0;
            let mut mask = 0;
            let ok = (self.xlib.XQueryPointer)(
                self.display,
                root,
                &mut child,
                &mut child_root,
                &mut root_x,
                &mut root_y,
                &mut win_x,
                &mut win_y,
                &mut mask,
            );
            if ok == 0 {
                return Err(InputError::Failed(
                    "XQueryPointer не нашёл указатель".to_string(),
                ));
            }
            Ok((root_x, root_y))
        }
    }
}

impl InputBackend for X11Backend {
    fn screen(&self) -> Result<ScreenSize, InputError> {
        // The root window is what a screen-capture session shares.
        // SAFETY: the display is live for the lifetime of the backend.
        let (width, height) = unsafe {
            let screen = (self.xlib.XDefaultScreen)(self.display);
            (
                (self.xlib.XDisplayWidth)(self.display, screen),
                (self.xlib.XDisplayHeight)(self.display, screen),
            )
        };
        if width <= 0 || height <= 0 {
            return Err(InputError::Failed(
                "X сообщил нулевой размер экрана".to_string(),
            ));
        }
        Ok(ScreenSize::new(width as u32, height as u32))
    }

    fn emit(&mut self, event: InputEvent) -> Result<(), InputError> {
        // SAFETY: every XTest call takes the live Display; the flush pushes the
        // request to the server before returning, so the next event (and the
        // controller's frame) sees it applied.
        unsafe {
            let ok = match event {
                InputEvent::Move { x, y } => {
                    let (px, py) = super::normalized_to_pixels(x, y, self.screen()?);
                    (self.xtst.XTestFakeMotionEvent)(self.display, -1, px, py, 0)
                }
                InputEvent::Button { button, pressed } => {
                    let number = match button {
                        MouseButton::Left => 1,
                        MouseButton::Middle => 2,
                        MouseButton::Right => 3,
                    };
                    (self.xtst.XTestFakeButtonEvent)(self.display, number, pressed as i32, 0)
                }
                InputEvent::Scroll { dx, dy } => {
                    // X11 has no wheel axis: buttons 4/5 are vertical, 6/7
                    // horizontal, one press per notch.
                    let mut ok = 1;
                    for _ in 0..dy.unsigned_abs() {
                        let number = if dy > 0 { 4 } else { 5 };
                        ok &= (self.xtst.XTestFakeButtonEvent)(self.display, number, 1, 0);
                        ok &= (self.xtst.XTestFakeButtonEvent)(self.display, number, 0, 0);
                    }
                    for _ in 0..dx.unsigned_abs() {
                        let number = if dx > 0 { 6 } else { 7 };
                        ok &= (self.xtst.XTestFakeButtonEvent)(self.display, number, 1, 0);
                        ok &= (self.xtst.XTestFakeButtonEvent)(self.display, number, 0, 0);
                    }
                    ok
                }
                InputEvent::Key { key, pressed } => {
                    let code = self.keycode(key)?;
                    (self.xtst.XTestFakeKeyEvent)(self.display, code.into(), pressed as i32, 0)
                }
            };
            (self.xlib.XFlush)(self.display);
            if ok == 0 {
                return Err(InputError::Failed("XTest отклонил событие".to_string()));
            }
        }
        Ok(())
    }
}

impl Drop for X11Backend {
    fn drop(&mut self) {
        // SAFETY: the display was opened by connect() and is closed once.
        unsafe { (self.xlib.XCloseDisplay)(self.display) };
    }
}

/// X11 keysym names. Printable ASCII uses the character itself (Latin-1
/// keysyms match their code points); anything else goes through the Unicode
/// keysym range so non-Latin layouts can still be typed.
fn keysym_name(key: Key) -> String {
    match key {
        Key::Character(c) => {
            if c.is_ascii_graphic() || c == ' ' {
                c.to_string()
            } else {
                // U+01000000 | codepoint is the "Unicode keysym" convention.
                format!("U{:04X}", c as u32)
            }
        }
        Key::Enter => "Return".to_string(),
        Key::Escape => "Escape".to_string(),
        Key::Backspace => "BackSpace".to_string(),
        Key::Tab => "Tab".to_string(),
        Key::Space => "space".to_string(),
        Key::ArrowUp => "Up".to_string(),
        Key::ArrowDown => "Down".to_string(),
        Key::ArrowLeft => "Left".to_string(),
        Key::ArrowRight => "Right".to_string(),
        Key::Home => "Home".to_string(),
        Key::End => "End".to_string(),
        Key::PageUp => "Prior".to_string(),
        Key::PageDown => "Next".to_string(),
        Key::Delete => "Delete".to_string(),
        Key::Insert => "Insert".to_string(),
        Key::F(n) => format!("F{n}"),
        Key::Ctrl => "Control_L".to_string(),
        Key::Alt => "Alt_L".to_string(),
        Key::Shift => "Shift_L".to_string(),
        Key::Meta => "Super_L".to_string(),
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    /// Touches the live pointer, so it is not part of the default run.
    #[test]
    #[ignore = "moves the real mouse pointer"]
    fn injects_a_real_pointer_move() {
        let mut backend = X11Backend::connect().expect("X11 backend");
        let screen = backend.screen().expect("screen size");
        backend
            .emit(InputEvent::Move { x: 0.25, y: 0.75 })
            .expect("move");
        let (x, y) = backend.pointer_position().expect("pointer");
        let expected_x = (screen.width as f64 * 0.25 - 1.0).round() as i32;
        let expected_y = (screen.height as f64 * 0.75 - 1.0).round() as i32;
        assert!(
            (x - expected_x).abs() <= 2 && (y - expected_y).abs() <= 2,
            "pointer at {x},{y}, expected about {expected_x},{expected_y}"
        );
    }
}
