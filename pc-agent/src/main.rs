//! Entry point of the host agent.
//!
//! Subcommands:
//!   (none)        diagnostics: input backend, screen capture, encoder
//!   update        check for a new build and install it; `--check` only reports
//!   --dev         dev mode: debug logging plus the LAN devlog stream
//!
//! Dev mode is driven by the environment as well, so a launcher or the future
//! tray app can turn it on without changing the command line:
//! `FRUNICATE_DEV=1`, `FRUNICATE_DEVLOG_URL`, `FRUNICATE_DEVLOG_TOKEN`.

use std::io::{IsTerminal, Write};

use frunicate_agent::{capture, input, logging, update};
use frunicate_agent::{log_debug, log_error, log_info, log_warn};

#[cfg(feature = "h264")]
use frunicate_agent::media::{EncodeSettings, VideoEncoder};

fn main() {
    let args: Vec<String> = std::env::args().skip(1).collect();
    if args.iter().any(|arg| arg == "--help" || arg == "-h") {
        usage();
        return;
    }
    let dev = args.iter().any(|arg| arg == "--dev");
    let mut config = logging::config_from_env();
    if dev {
        config.dev = true;
    }
    logging::init(config);

    log_info!(
        "агент {} ({}) запущен",
        update::current_version(),
        update::platform_key()
    );
    if logging::is_dev() {
        log_debug!("дев-режим включён");
    }

    if args.iter().any(|arg| arg == "update") {
        check_update(args.iter().any(|arg| arg == "--check"));
        // The stream is a static and is never dropped, so the last batch -- the
        // one that explains the outcome -- has to be pushed out explicitly.
        logging::flush();
        return;
    }
    if auto_update_enabled() {
        check_update(false);
    }
    let code = probe();
    logging::flush();
    // Double-clicking the binary opens a console that vanishes the moment the
    // process exits, which reads as "it crashed". When nobody is going to read
    // the output afterwards -- an interactive terminal and no arguments -- wait
    // for a key instead.
    if args.is_empty() && std::io::stdin().is_terminal() {
        pause();
    }
    if code != 0 {
        std::process::exit(code);
    }
}

fn usage() {
    println!("Frunicate agent {} ({})", update::current_version(), update::platform_key());
    println!();
    println!("  (без аргументов)  проверить ввод, захват экрана и энкодер");
    println!("  update            установить новую версию и перезапуститься");
    println!("  update --check    только проверить, есть ли новая версия");
    println!("  --dev             дев-режим: отладочные логи и отправка на лог-сервер");
    println!("  --help            эта справка");
    println!();
    println!("Переменные окружения: FRUNICATE_DEV, FRUNICATE_DEVLOG_URL,");
    println!("FRUNICATE_DEVLOG_TOKEN, FRUNICATE_UPDATE_BASE, FRUNICATE_AUTO_UPDATE.");
    println!();
    println!("Интерфейса пока нет: агент запускается из командной строки.");
}

fn pause() {
    // stderr is used for the logs, so the prompt goes to stdout to stay visible
    // in the console the user is looking at.
    print!("Нажмите Enter, чтобы закрыть окно… ");
    let _ = std::io::stdout().flush();
    let mut line = String::new();
    let _ = std::io::stdin().read_line(&mut line);
}

fn update_base() -> String {
    std::env::var("FRUNICATE_UPDATE_BASE")
        .ok()
        .filter(|value| !value.is_empty())
        .unwrap_or_else(|| update::DEFAULT_BASE.to_string())
}

fn auto_update_enabled() -> bool {
    match std::env::var("FRUNICATE_AUTO_UPDATE") {
        Ok(value) => {
            let value = value.trim().to_ascii_lowercase();
            !(value.is_empty() || value == "0" || value == "false" || value == "no")
        }
        Err(_) => false,
    }
}

/// Checks the release manifest and installs the new build unless `check_only`.
/// Returns true when the current build is the newest one.
fn check_update(check_only: bool) -> bool {
    let base = update_base();
    log_info!("проверяю обновления: {base}");
    let manifest = match update::check(&base) {
        Ok(found) => found,
        Err(failure) => {
            log_warn!("обновление не проверено: {failure}");
            return false;
        }
    };
    let Some(manifest) = manifest else {
        log_info!("установлена последняя версия {}", update::current_version());
        return true;
    };
    log_info!("доступна версия {}", manifest.version);
    if check_only {
        return false;
    }
    match update::apply(&manifest) {
        Ok(path) => {
            log_info!("обновление установлено: {}", path.display());
            // The running process is still the old image; a restart is what
            // actually switches versions.
            restart(&path);
            false
        }
        Err(failure) => {
            log_error!("обновление не установлено: {failure}");
            false
        }
    }
}

/// Replaces the current process with the freshly installed binary.
fn restart(path: &std::path::Path) {
    let args: Vec<String> = std::env::args()
        .skip(1)
        .filter(|arg| arg != "update" && arg != "--check")
        .collect();
    logging::flush();
    match std::process::Command::new(path).args(&args).spawn() {
        Ok(_) => std::process::exit(0),
        Err(failure) => log_error!("не удалось перезапуститься: {failure}"),
    }
}

fn probe() -> i32 {
    let backend = match input::backend() {
        Ok(backend) => backend,
        Err(failure) => {
            log_error!("{failure}");
            return 1;
        }
    };
    match backend.screen() {
        Ok(screen) => log_info!("ввод: доступен, экран {}x{}", screen.width, screen.height),
        Err(failure) => {
            log_error!("{failure}");
            return 1;
        }
    }

    let mut capturer = match capture::capturer() {
        Ok(capturer) => capturer,
        Err(failure) => {
            // Not fatal: input can still be injected, only the picture is
            // missing, and the message says exactly what is unsupported.
            log_warn!("захват: {failure}");
            return 0;
        }
    };
    let frame = match capturer.capture() {
        Ok(frame) => frame,
        Err(failure) => {
            log_error!("{failure}");
            return 1;
        }
    };
    log_info!(
        "захват: {}x{}, {} КБ RGBA",
        frame.width,
        frame.height,
        frame.rgba.len() / 1024
    );

    #[cfg(feature = "h264")]
    match VideoEncoder::new(frame.width, frame.height, EncodeSettings::default()) {
        Ok(mut encoder) => match encoder.encode(&frame) {
            Ok(packet) => log_info!(
                "энкодер: кадр {} КБ, keyframe={}",
                packet.data.len() / 1024,
                packet.keyframe
            ),
            Err(failure) => log_error!("{failure}"),
        },
        Err(failure) => log_error!("{failure}"),
    };
    #[cfg(not(feature = "h264"))]
    log_info!("энкодер: собран без фичи h264");
    0
}
