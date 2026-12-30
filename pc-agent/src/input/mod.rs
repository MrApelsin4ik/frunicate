//! Platform-independent part of input injection.
//!
//! The controller sends pointer positions as fractions of the captured screen,
//! not pixels: the controller does not know the host's resolution or DPI, and a
//! browser window showing the screen can be any size. Mapping happens here so
//! every backend shares one rounding and clamping rule.

use std::fmt;

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub struct ScreenSize {
    pub width: u32,
    pub height: u32,
}

impl ScreenSize {
    pub fn new(width: u32, height: u32) -> Self {
        Self { width, height }
    }
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum MouseButton {
    Left,
    Right,
    Middle,
}

#[derive(Debug, Clone, Copy, PartialEq)]
pub enum InputEvent {
    /// Pointer position as a fraction (0..=1) of the captured screen.
    Move {
        x: f64,
        y: f64,
    },
    Button {
        button: MouseButton,
        pressed: bool,
    },
    /// Wheel delta in "lines"; positive is up/left as in the DOM WheelEvent.
    Scroll {
        dx: i32,
        dy: i32,
    },
    /// A key in the DOM `KeyboardEvent.key` shape. Modifiers arrive as their
    /// own events (Control/Shift/Alt/Meta down before the key, up after), so
    /// there is a single source of truth and nothing to desynchronise; the
    /// session layer tracks what is still held and releases it on disconnect.
    Key {
        key: Key,
        pressed: bool,
    },
}

/// Keys the agent knows how to inject. Anything else is dropped rather than
/// guessed: injecting the wrong key into someone's desktop is worse than
/// dropping it.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum Key {
    Character(char),
    Enter,
    Escape,
    Backspace,
    Tab,
    Space,
    ArrowUp,
    ArrowDown,
    ArrowLeft,
    ArrowRight,
    Home,
    End,
    PageUp,
    PageDown,
    Delete,
    Insert,
    F(u8),
    Ctrl,
    Alt,
    Shift,
    Meta,
}

impl fmt::Display for Key {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        match self {
            Key::Character(c) => write!(f, "Character({c})"),
            Key::F(n) => write!(f, "F{n}"),
            other => write!(f, "{other:?}"),
        }
    }
}

impl Key {
    /// Parses the DOM `KeyboardEvent.key` value. Returns `None` for keys the
    /// agent will not inject (media keys, IME composition, exotic symbols).
    pub fn from_dom(key: &str) -> Option<Self> {
        let parsed = match key {
            "Enter" => Key::Enter,
            "Escape" => Key::Escape,
            "Backspace" => Key::Backspace,
            "Tab" => Key::Tab,
            " " => Key::Space,
            "ArrowUp" => Key::ArrowUp,
            "ArrowDown" => Key::ArrowDown,
            "ArrowLeft" => Key::ArrowLeft,
            "ArrowRight" => Key::ArrowRight,
            "Home" => Key::Home,
            "End" => Key::End,
            "PageUp" => Key::PageUp,
            "PageDown" => Key::PageDown,
            "Delete" => Key::Delete,
            "Insert" => Key::Insert,
            "Control" => Key::Ctrl,
            "Alt" => Key::Alt,
            "Shift" => Key::Shift,
            "Meta" => Key::Meta,
            _ => {
                if let Some(n) = key.strip_prefix('F').and_then(|n| n.parse::<u8>().ok()) {
                    if (1..=24).contains(&n) {
                        return Some(Key::F(n));
                    }
                    return None;
                }
                let mut chars = key.chars();
                match (chars.next(), chars.next()) {
                    // One printable character only: a paste-like multi-char
                    // value is not a key press.
                    (Some(c), None) if !c.is_control() => Key::Character(c),
                    _ => return None,
                }
            }
        };
        Some(parsed)
    }

    pub fn is_modifier(&self) -> bool {
        matches!(self, Key::Ctrl | Key::Alt | Key::Shift | Key::Meta)
    }
}

/// Maps a fraction of the screen to a pixel position.
///
/// Values outside 0..=1 are clamped rather than rejected: a controller that
/// drags slightly past the edge should pin the pointer to the edge, not lose
/// the event. The last pixel is `size - 1` because pixel coordinates are
/// inclusive.
pub fn normalized_to_pixels(x: f64, y: f64, screen: ScreenSize) -> (i32, i32) {
    if screen.width == 0 || screen.height == 0 {
        return (0, 0);
    }
    let max_x = screen.width.saturating_sub(1) as f64;
    let max_y = screen.height.saturating_sub(1) as f64;
    let px = (clamp_unit(x) * max_x).round() as i32;
    let py = (clamp_unit(y) * max_y).round() as i32;
    (px, py)
}

fn clamp_unit(value: f64) -> f64 {
    if value.is_nan() {
        return 0.0;
    }
    value.clamp(0.0, 1.0)
}

/// The managed side of a session.
pub trait InputBackend {
    /// Size of the screen that is being captured.
    fn screen(&self) -> Result<ScreenSize, InputError>;
    fn emit(&mut self, event: InputEvent) -> Result<(), InputError>;
}

#[derive(Debug)]
pub enum InputError {
    /// The platform cannot inject input at all (no display, Wayland without a
    /// portal, missing permission). Not retryable by the caller.
    Unsupported(String),
    Failed(String),
}

impl fmt::Display for InputError {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        match self {
            InputError::Unsupported(reason) => write!(f, "input injection unavailable: {reason}"),
            InputError::Failed(reason) => write!(f, "input injection failed: {reason}"),
        }
    }
}

impl std::error::Error for InputError {}

#[cfg(windows)]
pub mod win;
#[cfg(unix)]
pub mod x11;

/// Picks the backend for this build target.
#[cfg(unix)]
pub fn backend() -> Result<Box<dyn InputBackend>, InputError> {
    Ok(Box::new(x11::X11Backend::connect()?))
}

#[cfg(windows)]
pub fn backend() -> Result<Box<dyn InputBackend>, InputError> {
    Ok(Box::new(win::WindowsBackend::new()?))
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn maps_fractions_to_pixels_inclusively() {
        let screen = ScreenSize::new(1920, 1080);
        assert_eq!(normalized_to_pixels(0.0, 0.0, screen), (0, 0));
        assert_eq!(normalized_to_pixels(1.0, 1.0, screen), (1919, 1079));
        assert_eq!(normalized_to_pixels(0.5, 0.5, screen), (960, 540));
    }

    #[test]
    fn clamps_out_of_range_and_nan() {
        let screen = ScreenSize::new(800, 600);
        assert_eq!(normalized_to_pixels(-0.4, 2.0, screen), (0, 599));
        assert_eq!(normalized_to_pixels(f64::NAN, f64::NAN, screen), (0, 0));
    }

    #[test]
    fn parses_known_dom_keys() {
        assert_eq!(Key::from_dom("a"), Some(Key::Character('a')));
        assert_eq!(Key::from_dom("я"), Some(Key::Character('я')));
        assert_eq!(Key::from_dom("Enter"), Some(Key::Enter));
        assert_eq!(Key::from_dom("F12"), Some(Key::F(12)));
        assert_eq!(Key::from_dom("Control"), Some(Key::Ctrl));
        // Nothing is guessed: unknown, multi-character and control keys drop.
        assert_eq!(Key::from_dom("F25"), None);
        assert_eq!(Key::from_dom("Paste"), None);
        assert_eq!(Key::from_dom("MediaPlayPause"), None);
        assert_eq!(Key::from_dom("\u{7}"), None);
    }

    #[test]
    fn zero_sized_screen_does_not_panic() {
        assert_eq!(
            normalized_to_pixels(0.5, 0.5, ScreenSize::new(0, 0)),
            (0, 0)
        );
    }
}
