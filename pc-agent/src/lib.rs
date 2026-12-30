//! Frunicate host agent.
//!
//! The agent is the *managed* side of a remote-control session: it captures the
//! screen and injects the controller's mouse and keyboard into the OS. The
//! controller stays in the browser.
//!
//! Only the input side lives here for now. Screen capture and the WebRTC
//! pipeline come next; keeping input in its own module means the platform
//! behaviour can be tested on its own.

pub mod capture;
pub mod input;
pub mod logging;
#[cfg(feature = "h264")]
pub mod media;

pub mod update;

/// Logging macros. They exist so call sites stay short while the sink (stderr,
/// plus the LAN stream in dev mode) is decided once at startup.
#[macro_export]
macro_rules! log_debug {
    ($($arg:tt)*) => { $crate::logging::debug(format_args!($($arg)*)) };
}

#[macro_export]
macro_rules! log_info {
    ($($arg:tt)*) => { $crate::logging::info(format_args!($($arg)*)) };
}

#[macro_export]
macro_rules! log_warn {
    ($($arg:tt)*) => { $crate::logging::warn(format_args!($($arg)*)) };
}

#[macro_export]
macro_rules! log_error {
    ($($arg:tt)*) => { $crate::logging::error(format_args!($($arg)*)) };
}
