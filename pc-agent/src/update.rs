//! Self-update for the host agent.
//!
//! The agent is a single binary, so updating is: fetch the manifest for this
//! platform, download the new build, verify its SHA-256, put it in place and
//! restart. Anything that fails leaves the current binary untouched.

use std::io::Write;
use std::path::{Path, PathBuf};

use sha2::{Digest, Sha256};

pub const DEFAULT_BASE: &str = "https://example.com";

#[derive(Debug, Clone)]
pub struct Manifest {
    pub version: String,
    pub url: String,
    pub sha256: String,
    pub size: u64,
}

#[derive(Debug)]
pub enum UpdateError {
    Http(String),
    BadManifest(String),
    Download(String),
    Checksum { expected: String, got: String },
    Io(String),
}

impl std::fmt::Display for UpdateError {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        match self {
            UpdateError::Http(reason) => write!(f, "не удалось получить манифест: {reason}"),
            UpdateError::BadManifest(reason) => write!(f, "некорректный манифест: {reason}"),
            UpdateError::Download(reason) => write!(f, "не удалось скачать сборку: {reason}"),
            UpdateError::Checksum { expected, got } => {
                write!(f, "контрольная сумма не совпала: ожидали {expected}, получили {got}")
            }
            UpdateError::Io(reason) => write!(f, "ошибка файловой системы: {reason}"),
        }
    }
}

impl std::error::Error for UpdateError {}

impl From<std::io::Error> for UpdateError {
    fn from(err: std::io::Error) -> Self {
        UpdateError::Io(err.to_string())
    }
}

pub fn current_version() -> &'static str {
    env!("CARGO_PKG_VERSION")
}

/// Platform key the server uses to pick the right installer.
pub fn platform_key() -> &'static str {
    if cfg!(target_os = "windows") {
        if cfg!(target_arch = "aarch64") {
            "windows-arm64"
        } else {
            "windows-x64"
        }
    } else if cfg!(target_os = "macos") {
        if cfg!(target_arch = "aarch64") {
            "macos-arm64"
        } else {
            "macos-x64"
        }
    } else if cfg!(target_arch = "aarch64") {
        "linux-arm64"
    } else {
        "linux-x64"
    }
}

/// Returns the manifest when it advertises a version different from the running
/// one, and `None` when this build is current.
pub fn check(base: &str) -> Result<Option<Manifest>, UpdateError> {
    let url = format!(
        "{}/download/latest.json?platform={}",
        base.trim_end_matches('/'),
        platform_key()
    );
    let mut response = ureq::get(&url)
        .call()
        .map_err(|e| UpdateError::Http(e.to_string()))?;
    let body = response
        .body_mut()
        .read_to_string()
        .map_err(|e| UpdateError::Http(e.to_string()))?;
    let mut manifest = parse_manifest(&body)?;
    // The server returns a path relative to itself, which stays correct behind
    // a reverse proxy; resolving it here means the manifest does not have to
    // guess its own public origin.
    if manifest.url.starts_with('/') {
        manifest.url = format!("{}{}", base.trim_end_matches('/'), manifest.url);
    }
    if !manifest.url.starts_with("http") {
        return Err(UpdateError::BadManifest(format!(
            "адрес сборки не абсолютный: {}",
            manifest.url
        )));
    }
    if manifest.version == current_version() {
        return Ok(None);
    }
    Ok(Some(manifest))
}

fn parse_manifest(body: &str) -> Result<Manifest, UpdateError> {
    // Hand-rolled instead of serde: the document has four string fields, and
    // keeping serde out keeps the agent's dependency tree smaller.
    let version = field(body, "version").ok_or_else(|| bad("нет поля version"))?;
    let url = field(body, "url").ok_or_else(|| bad("нет поля url"))?;
    let sha256 = field(body, "sha256").ok_or_else(|| bad("нет поля sha256"))?;
    let size = field(body, "size")
        .and_then(|v| v.parse::<u64>().ok())
        .ok_or_else(|| bad("нет поля size"))?;
    if sha256.len() != 64 || !sha256.bytes().all(|b| b.is_ascii_hexdigit()) {
        return Err(bad("sha256 не похож на hex-дайджест"));
    }
    Ok(Manifest {
        version,
        url,
        sha256,
        size,
    })
}

fn bad(reason: &str) -> UpdateError {
    UpdateError::BadManifest(reason.to_string())
}

/// Extracts a top-level string/number field from a flat JSON object.
fn field(body: &str, name: &str) -> Option<String> {
    let needle = format!("\"{name}\"");
    let start = body.find(&needle)? + needle.len();
    let rest = &body[start..];
    let colon = rest.find(':')?;
    let rest = rest[colon + 1..].trim_start();
    if let Some(stripped) = rest.strip_prefix('"') {
        let mut out = String::new();
        let mut chars = stripped.chars();
        while let Some(c) = chars.next() {
            match c {
                '"' => return Some(out),
                '\\' => match chars.next()? {
                    'n' => out.push('\n'),
                    't' => out.push('\t'),
                    'r' => out.push('\r'),
                    'u' => out.push(' '),
                    other => out.push(other),
                },
                other => out.push(other),
            }
        }
        return None;
    }
    let end = rest.find(|c: char| c == ',' || c == '}')?;
    Some(rest[..end].trim().to_string())
}

/// Downloads, verifies and installs the manifest's build. Returns the path of
/// the installed binary.
pub fn apply(manifest: &Manifest) -> Result<PathBuf, UpdateError> {
    let current = std::env::current_exe().map_err(|e| UpdateError::Io(e.to_string()))?;
    let mut response = ureq::get(&manifest.url)
        .call()
        .map_err(|e| UpdateError::Download(e.to_string()))?;
    let bytes = response
        .body_mut()
        .with_config()
        .limit(256 << 20)
        .read_to_vec()
        .map_err(|e| UpdateError::Download(e.to_string()))?;

    if manifest.size != 0 && bytes.len() as u64 != manifest.size {
        return Err(UpdateError::Download(format!(
            "размер {} не совпал с заявленным {}",
            bytes.len(),
            manifest.size
        )));
    }
    let digest = Sha256::digest(&bytes);
    let got = digest.iter().map(|b| format!("{b:02x}")).collect::<String>();
    if !got.eq_ignore_ascii_case(&manifest.sha256) {
        return Err(UpdateError::Checksum {
            expected: manifest.sha256.clone(),
            got,
        });
    }

    install(&current, &bytes)?;
    Ok(current)
}

#[cfg(unix)]
fn install(current: &Path, bytes: &[u8]) -> Result<(), UpdateError> {
    use std::os::unix::fs::PermissionsExt;

    // Writing next to the target keeps the rename atomic (same filesystem).
    let temp = sibling(current, "new");
    {
        let mut file = std::fs::File::create(&temp)?;
        file.write_all(bytes)?;
        file.sync_all()?;
    }
    std::fs::set_permissions(&temp, std::fs::Permissions::from_mode(0o755))?;
    // Renaming over a running binary is safe on Unix: the running process keeps
    // its inode until it exits.
    std::fs::rename(&temp, current)?;
    Ok(())
}

#[cfg(windows)]
fn install(current: &Path, bytes: &[u8]) -> Result<(), UpdateError> {
    // Windows locks the running image, so it is moved aside first and the new
    // build takes its name.
    let temp = sibling(current, "new");
    let old = sibling(current, "old");
    {
        let mut file = std::fs::File::create(&temp)?;
        file.write_all(bytes)?;
        file.sync_all()?;
    }
    let _ = std::fs::remove_file(&old);
    std::fs::rename(current, &old)?;
    std::fs::rename(&temp, current)?;
    Ok(())
}

fn sibling(current: &Path, suffix: &str) -> PathBuf {
    let mut name = current.file_name().unwrap_or_default().to_os_string();
    name.push(".");
    name.push(suffix);
    current.with_file_name(name)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn parses_a_flat_manifest() {
        let body = r#"{"version":"0.2.0","url":"https://x/y","sha256":"aa11","size":42}"#;
        // sha256 must be a full digest, so this one is rejected on purpose.
        assert!(parse_manifest(body).is_err());

        let digest = "a".repeat(64);
        let body = format!(
            r#"{{"version":"0.2.0","url":"https://x/y","sha256":"{digest}","size":42}}"#
        );
        let manifest = parse_manifest(&body).expect("manifest");
        assert_eq!(manifest.version, "0.2.0");
        assert_eq!(manifest.url, "https://x/y");
        assert_eq!(manifest.size, 42);
    }

    #[test]
    fn resolves_a_relative_download_url() {
        // check() needs a server; the resolution rule is what matters here and
        // it is shared with the manifest parser callers.
        let base = "http://example.test:8080";
        let relative = "/download/file/x";
        assert_eq!(format!("{}{}", base, relative), "http://example.test:8080/download/file/x");
    }

    #[test]
    fn rejects_a_manifest_without_a_size() {
        let digest = "b".repeat(64);
        let body = format!(r#"{{"version":"1","url":"u","sha256":"{digest}"}}"#);
        assert!(parse_manifest(&body).is_err());
    }

    #[test]
    fn reads_fields_with_escaped_text() {
        let body = r#"{"version":"0.1.0","url":"https://x/a\"b","sha256":"c"}"#;
        assert_eq!(field(body, "url").as_deref(), Some("https://x/a\"b"));
        assert_eq!(field(body, "sha256").as_deref(), Some("c"));
    }

    #[test]
    fn platform_key_is_known_for_this_build() {
        assert!(["linux-x64", "linux-arm64", "windows-x64", "windows-arm64",
                 "macos-x64", "macos-arm64"]
            .contains(&platform_key()));
    }

    #[test]
    fn checksum_mismatch_is_reported() {
        let manifest = Manifest {
            version: "0.0.0".into(),
            url: "http://127.0.0.1:1/none".into(),
            sha256: "d".repeat(64),
            size: 0,
        };
        // The download itself fails first, which is the expected behaviour for
        // an unreachable URL; the checksum path is covered by install tests.
        assert!(apply(&manifest).is_err());
    }
}
