//! Logging and development mode.
//!
//! The agent runs on someone else's desktop, where reading a log file means
//! asking them for it. Dev mode therefore streams every line to a LAN log sink
//! (see `devlog/`), so behaviour can be watched from the machine that is
//! driving the test. Outside dev mode lines go to stderr only, so nothing
//! leaves the computer unless asked.

use std::fmt;
use std::io::Write;
use std::sync::mpsc::{self, Receiver, SyncSender, Sender};
use std::sync::OnceLock;
use std::time::{Duration, SystemTime, UNIX_EPOCH};

#[derive(Clone, Copy, PartialEq, Eq, PartialOrd, Ord, Debug)]
pub enum Level {
    Debug,
    Info,
    Warn,
    Error,
}

impl Level {
    fn as_str(self) -> &'static str {
        match self {
            Level::Debug => "debug",
            Level::Info => "info",
            Level::Warn => "warn",
            Level::Error => "error",
        }
    }
}

#[derive(Clone)]
pub struct DevlogConfig {
    pub url: String,
    pub token: Option<String>,
}

pub struct Config {
    /// Dev mode raises the level to debug and enables the devlog stream when a
    /// URL is configured.
    pub dev: bool,
    pub devlog: Option<DevlogConfig>,
}

struct Logger {
    dev: bool,
    sender: Option<Sender<Message>>,
}

enum Message {
    Entry(Entry),
    /// Sent by `flush`: the stream posts what it has and acknowledges.
    Flush(SyncSender<()>),
}

#[derive(Clone)]
struct Entry {
    at: i64,
    level: Level,
    msg: String,
}

static LOGGER: OnceLock<Logger> = OnceLock::new();

/// Installs the logger. Calling it twice is a no-op, which keeps tests and
/// repeated initialisation harmless.
pub fn init(config: Config) {
    let sender = config.devlog.as_ref().map(|devlog| start_stream(devlog.clone()));
    let _ = LOGGER.set(Logger {
        dev: config.dev,
        sender,
    });
}

/// Reads dev mode and the devlog target from the environment, so no flag has to
/// be threaded through every entry point.
pub fn config_from_env() -> Config {
    let dev = flag("FRUNICATE_DEV");
    let url = std::env::var("FRUNICATE_DEVLOG_URL").ok().filter(|v| !v.is_empty());
    Config {
        dev,
        devlog: url.map(|url| DevlogConfig {
            url,
            token: std::env::var("FRUNICATE_DEVLOG_TOKEN").ok().filter(|v| !v.is_empty()),
        }),
    }
}

pub fn is_dev() -> bool {
    LOGGER.get().map(|logger| logger.dev).unwrap_or(false)
}

pub fn log(level: Level, args: fmt::Arguments<'_>) {
    let message = args.to_string();
    let logger = LOGGER.get();
    let dev = logger.map(|l| l.dev).unwrap_or(false);
    if level == Level::Debug && !dev {
        return;
    }
    {
        let stderr = std::io::stderr();
        let mut handle = stderr.lock();
        let _ = writeln!(handle, "{:5} {message}", level.as_str().to_uppercase());
    }
    if let Some(sender) = logger.and_then(|l| l.sender.as_ref()) {
        // A full channel drops the line instead of blocking the caller: the
        // agent must keep capturing even if the log sink stalls.
        let _ = sender.send(Message::Entry(Entry {
            at: now_ms(),
            level,
            msg: message,
        }));
    }
}

pub fn debug(args: fmt::Arguments<'_>) {
    log(Level::Debug, args);
}

pub fn info(args: fmt::Arguments<'_>) {
    log(Level::Info, args);
}

pub fn warn(args: fmt::Arguments<'_>) {
    log(Level::Warn, args);
}

pub fn error(args: fmt::Arguments<'_>) {
    log(Level::Error, args);
}

fn flag(name: &str) -> bool {
    match std::env::var(name) {
        Ok(value) => {
            let value = value.trim().to_ascii_lowercase();
            !(value.is_empty() || value == "0" || value == "false" || value == "no")
        }
        Err(_) => false,
    }
}

fn now_ms() -> i64 {
    SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .map(|d| d.as_millis() as i64)
        .unwrap_or(0)
}

fn hostname() -> String {
    if let Ok(name) = std::env::var("COMPUTERNAME").or_else(|_| std::env::var("HOSTNAME")) {
        if !name.is_empty() {
            return name;
        }
    }
    // Windows always sets COMPUTERNAME; on Unix the file is the reliable
    // source, because a launcher rarely exports HOSTNAME.
    std::fs::read_to_string("/etc/hostname")
        .ok()
        .map(|name| name.trim().to_string())
        .filter(|name| !name.is_empty())
        .unwrap_or_else(|| "unknown".to_string())
}

/// Starts the batching thread and returns the channel feeding it.
/// Blocks until every queued line has been sent. Called once on the way out:
/// the stream lives in a static, so it is never dropped and would otherwise
/// lose the last batch -- which is exactly the part that explains a failure.
pub fn flush() {
    let Some(sender) = LOGGER.get().and_then(|logger| logger.sender.as_ref()) else {
        return;
    };
    let (done, wait) = mpsc::sync_channel(0);
    if sender.send(Message::Flush(done)).is_ok() {
        let _ = wait.recv_timeout(Duration::from_secs(3));
    }
}

fn start_stream(config: DevlogConfig) -> Sender<Message> {
    let (sender, receiver) = mpsc::channel();
    std::thread::Builder::new()
        .name("devlog".to_string())
        .spawn(move || stream_loop(config, receiver))
        .ok();
    sender
}

fn stream_loop(config: DevlogConfig, receiver: Receiver<Message>) {
    const BATCH_LINES: usize = 40;
    const FLUSH_EVERY: Duration = Duration::from_millis(500);

    let mut pending: Vec<Entry> = Vec::with_capacity(BATCH_LINES);
    loop {
        match receiver.recv_timeout(FLUSH_EVERY) {
            Ok(Message::Entry(entry)) => {
                pending.push(entry);
                while let Ok(next) = receiver.try_recv() {
                    match next {
                        Message::Entry(entry) => pending.push(entry),
                        Message::Flush(ack) => {
                            send_pending(&config, &mut pending);
                            let _ = ack.send(());
                        }
                    }
                    if pending.len() >= BATCH_LINES {
                        break;
                    }
                }
                if pending.len() >= BATCH_LINES {
                    send_pending(&config, &mut pending);
                }
            }
            Ok(Message::Flush(ack)) => {
                send_pending(&config, &mut pending);
                let _ = ack.send(());
            }
            Err(mpsc::RecvTimeoutError::Timeout) => send_pending(&config, &mut pending),
            Err(mpsc::RecvTimeoutError::Disconnected) => {
                send_pending(&config, &mut pending);
                return;
            }
        }
    }
}

fn send_pending(config: &DevlogConfig, pending: &mut Vec<Entry>) {
    if pending.is_empty() {
        return;
    }
    let lines: Vec<String> = pending
        .drain(..)
        .map(|entry| {
            format!(
                r#"{{"at":{},"level":"{}","msg":{}}}"#,
                entry.at,
                entry.level.as_str(),
                json_string(&entry.msg)
            )
        })
        .collect();
    let body = format!(
        r#"{{"app":"agent","version":"{}","host":{},"lines":[{}]}}"#,
        env!("CARGO_PKG_VERSION"),
        json_string(&hostname()),
        lines.join(",")
    );
    // Failure is reported once per batch to stderr and otherwise ignored: a
    // broken log sink must never take the session down.
    if let Err(failure) = post(config, &body) {
        eprintln!("warn  devlog: {failure}");
    }
}

fn post(config: &DevlogConfig, body: &str) -> Result<(), String> {
    let mut request = ureq::post(&config.url).header("Content-Type", "application/json");
    if let Some(token) = &config.token {
        request = request.header("X-Devlog-Token", token);
    }
    request
        .send(body)
        .map(|_| ())
        .map_err(|e| e.to_string())
}

/// Minimal JSON string escaping: log lines are free text and may contain quotes
/// and newlines.
fn json_string(value: &str) -> String {
    let mut out = String::with_capacity(value.len() + 2);
    out.push('"');
    for ch in value.chars() {
        match ch {
            '"' => out.push_str("\\\""),
            '\\' => out.push_str("\\\\"),
            '\n' => out.push_str("\\n"),
            '\r' => out.push_str("\\r"),
            '\t' => out.push_str("\\t"),
            c if (c as u32) < 0x20 => out.push_str(&format!("\\u{:04x}", c as u32)),
            c => out.push(c),
        }
    }
    out.push('"');
    out
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn escapes_free_text_for_json() {
        assert_eq!(json_string("a\"b\nc\\d"), r#""a\"b\nc\\d""#);
        assert_eq!(json_string("кириллица"), "\"кириллица\"");
    }

    #[test]
    fn env_flag_treats_zero_and_empty_as_off() {
        // The helper reads the environment, so the assertions run against the
        // values set here rather than the machine's defaults.
        std::env::set_var("FRUNICATE_TEST_FLAG", "1");
        assert!(flag("FRUNICATE_TEST_FLAG"));
        std::env::set_var("FRUNICATE_TEST_FLAG", "false");
        assert!(!flag("FRUNICATE_TEST_FLAG"));
        std::env::set_var("FRUNICATE_TEST_FLAG", "");
        assert!(!flag("FRUNICATE_TEST_FLAG"));
        std::env::remove_var("FRUNICATE_TEST_FLAG");
    }
}
