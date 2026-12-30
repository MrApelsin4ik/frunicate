//! Windows backend.
//!
//! Input goes through `SendInput`, which is what a controller expects from a
//! remote-desktop tool: no focus requirement, works for the foreground desktop.
//!
//! Coordinates are absolute within the primary screen: `MOUSEEVENTF_ABSOLUTE`
//! expects 0..=65535 over the desktop, not pixels, and mixing it with
//! `MOUSEEVENTF_VIRTUALDESK` would shift the origin on multi-monitor setups, so
//! the pixels are scaled here instead.

use std::mem::size_of;

use windows_sys::Win32::UI::Input::KeyboardAndMouse::{
    SendInput, INPUT, INPUT_0, INPUT_KEYBOARD, INPUT_MOUSE, KEYBDINPUT, KEYBD_EVENT_FLAGS,
    KEYEVENTF_KEYUP, KEYEVENTF_UNICODE, MOUSEEVENTF_ABSOLUTE, MOUSEEVENTF_HWHEEL,
    MOUSEEVENTF_LEFTDOWN, MOUSEEVENTF_LEFTUP, MOUSEEVENTF_MIDDLEDOWN, MOUSEEVENTF_MIDDLEUP,
    MOUSEEVENTF_MOVE, MOUSEEVENTF_RIGHTDOWN, MOUSEEVENTF_RIGHTUP, MOUSEEVENTF_WHEEL, MOUSEINPUT,
    MOUSE_EVENT_FLAGS, VK_BACK, VK_CONTROL, VK_DELETE, VK_DOWN, VK_END, VK_ESCAPE, VK_F1, VK_HOME,
    VK_INSERT, VK_LEFT, VK_LWIN, VK_MENU, VK_NEXT, VK_PRIOR, VK_RETURN, VK_RIGHT, VK_SHIFT,
    VK_SPACE, VK_TAB, VK_UP,
};
use windows_sys::Win32::UI::WindowsAndMessaging::{GetSystemMetrics, SM_CXSCREEN, SM_CYSCREEN};

use super::{InputBackend, InputError, InputEvent, Key, MouseButton, ScreenSize};

/// One wheel notch, as SendInput expects it (not exported by windows-sys).
const WHEEL_DELTA: i32 = 120;

pub struct WindowsBackend {
    screen: ScreenSize,
}

impl WindowsBackend {
    pub fn new() -> Result<Self, InputError> {
        // SAFETY: GetSystemMetrics has no preconditions.
        let (width, height) =
            unsafe { (GetSystemMetrics(SM_CXSCREEN), GetSystemMetrics(SM_CYSCREEN)) };
        if width <= 0 || height <= 0 {
            return Err(InputError::Unsupported(
                "Windows сообщил нулевой размер экрана".to_string(),
            ));
        }
        Ok(Self {
            screen: ScreenSize::new(width as u32, height as u32),
        })
    }

    fn send(&self, input: INPUT) -> Result<(), InputError> {
        // SAFETY: the slice has exactly one element and cbSize is the real
        // struct size, which is what SendInput validates.
        let sent = unsafe { SendInput(1, &input, size_of::<INPUT>() as i32) };
        if sent != 1 {
            return Err(InputError::Failed(
                "SendInput не принял событие".to_string(),
            ));
        }
        Ok(())
    }

    fn mouse(
        &self,
        flags: MOUSE_EVENT_FLAGS,
        dx: i32,
        dy: i32,
        data: i32,
    ) -> Result<(), InputError> {
        let mut input: INPUT = unsafe { std::mem::zeroed() };
        input.r#type = INPUT_MOUSE;
        input.Anonymous = INPUT_0 {
            mi: MOUSEINPUT {
                dx,
                dy,
                mouseData: data as u32,
                dwFlags: flags,
                time: 0,
                dwExtraInfo: 0,
            },
        };
        self.send(input)
    }

    fn key(&self, vk: u16, pressed: bool) -> Result<(), InputError> {
        let mut input: INPUT = unsafe { std::mem::zeroed() };
        input.r#type = INPUT_KEYBOARD;
        input.Anonymous = INPUT_0 {
            ki: KEYBDINPUT {
                wVk: vk,
                wScan: 0,
                dwFlags: if pressed {
                    KEYBD_EVENT_FLAGS::default()
                } else {
                    KEYEVENTF_KEYUP
                },
                time: 0,
                dwExtraInfo: 0,
            },
        };
        self.send(input)
    }

    /// Types a character regardless of the active keyboard layout: the Unicode
    /// path needs no keycode mapping and cannot mistype on an unexpected layout.
    fn character(&self, c: char, pressed: bool) -> Result<(), InputError> {
        let mut buffer = [0u16; 2];
        let flags = KEYEVENTF_UNICODE
            | if pressed {
                KEYBD_EVENT_FLAGS::default()
            } else {
                KEYEVENTF_KEYUP
            };
        for unit in c.encode_utf16(&mut buffer) {
            let mut input: INPUT = unsafe { std::mem::zeroed() };
            input.r#type = INPUT_KEYBOARD;
            input.Anonymous = INPUT_0 {
                ki: KEYBDINPUT {
                    wVk: 0,
                    wScan: *unit,
                    dwFlags: flags,
                    time: 0,
                    dwExtraInfo: 0,
                },
            };
            self.send(input)?;
        }
        Ok(())
    }
}

/// Pixel position to the 0..=65535 scale `MOUSEEVENTF_ABSOLUTE` uses.
fn absolute(px: i32, py: i32, screen: ScreenSize) -> (i32, i32) {
    let scale = |value: i32, size: u32| -> i32 {
        let max = size.saturating_sub(1).max(1) as i64;
        ((value as i64 * 65535) / max) as i32
    };
    (scale(px, screen.width), scale(py, screen.height))
}

fn virtual_key(key: Key) -> Option<u16> {
    let vk = match key {
        Key::Enter => VK_RETURN,
        Key::Escape => VK_ESCAPE,
        Key::Backspace => VK_BACK,
        Key::Tab => VK_TAB,
        Key::Space => VK_SPACE,
        Key::ArrowUp => VK_UP,
        Key::ArrowDown => VK_DOWN,
        Key::ArrowLeft => VK_LEFT,
        Key::ArrowRight => VK_RIGHT,
        Key::Home => VK_HOME,
        Key::End => VK_END,
        Key::PageUp => VK_PRIOR,
        Key::PageDown => VK_NEXT,
        Key::Delete => VK_DELETE,
        Key::Insert => VK_INSERT,
        Key::Ctrl => VK_CONTROL,
        Key::Alt => VK_MENU,
        Key::Shift => VK_SHIFT,
        Key::Meta => VK_LWIN,
        Key::F(n) if (1..=24).contains(&n) => VK_F1 + (n as u16 - 1),
        _ => return None,
    };
    Some(vk)
}

impl InputBackend for WindowsBackend {
    fn screen(&self) -> Result<ScreenSize, InputError> {
        Ok(self.screen)
    }

    fn emit(&mut self, event: InputEvent) -> Result<(), InputError> {
        match event {
            InputEvent::Move { x, y } => {
                let (px, py) = super::normalized_to_pixels(x, y, self.screen);
                let (ax, ay) = absolute(px, py, self.screen);
                self.mouse(MOUSEEVENTF_MOVE | MOUSEEVENTF_ABSOLUTE, ax, ay, 0)
            }
            InputEvent::Button { button, pressed } => {
                let flags = match (button, pressed) {
                    (MouseButton::Left, true) => MOUSEEVENTF_LEFTDOWN,
                    (MouseButton::Left, false) => MOUSEEVENTF_LEFTUP,
                    (MouseButton::Right, true) => MOUSEEVENTF_RIGHTDOWN,
                    (MouseButton::Right, false) => MOUSEEVENTF_RIGHTUP,
                    (MouseButton::Middle, true) => MOUSEEVENTF_MIDDLEDOWN,
                    (MouseButton::Middle, false) => MOUSEEVENTF_MIDDLEUP,
                };
                self.mouse(flags, 0, 0, 0)
            }
            InputEvent::Scroll { dx, dy } => {
                // SendInput wants whole notches: WHEEL_DELTA per line.
                if dy != 0 {
                    self.mouse(MOUSEEVENTF_WHEEL, 0, 0, dy * WHEEL_DELTA as i32)?;
                }
                if dx != 0 {
                    self.mouse(MOUSEEVENTF_HWHEEL, 0, 0, dx * WHEEL_DELTA as i32)?;
                }
                Ok(())
            }
            InputEvent::Key { key, pressed } => match key {
                Key::Character(c) => self.character(c, pressed),
                other => match virtual_key(other) {
                    Some(vk) => self.key(vk, pressed),
                    None => Err(InputError::Failed(format!(
                        "клавиша {other} не поддерживается"
                    ))),
                },
            },
        }
    }
}
