use crate::{PlatformError, PlatformResult};
use std::ffi::{CStr, OsString, c_char, c_int};
use std::io::Read;
use std::process::{Command, Stdio};
use std::time::{Duration, Instant};

unsafe extern "C" {
    fn hacbox_mac_tun_service(action: *const c_char) -> c_int;
    fn hacbox_transparent_main(action: *const c_char) -> c_int;
}

#[derive(Debug, PartialEq, Eq)]
enum HostRequest {
    Tun(&'static CStr),
    Transparent(&'static CStr),
    Invalid,
}

fn parse_request(args: &[OsString]) -> Option<HostRequest> {
    let flag = args.first()?.to_str()?;
    let tun = match flag {
        "--macos-tun-service" => true,
        "--macos-transparent" => false,
        _ => return None,
    };
    let [_, operation] = args else {
        return Some(HostRequest::Invalid);
    };
    let op = match operation.to_str() {
        Some("status") => c"status",
        Some("install") => c"install",
        Some("uninstall") => c"uninstall",
        Some("run") if !tun => c"run",
        _ => return Some(HostRequest::Invalid),
    };
    Some(if tun {
        HostRequest::Tun(op)
    } else {
        HostRequest::Transparent(op)
    })
}

/// Must run on the main thread before the single-instance guard or Rune.
/// The native entry points additionally validate the calling process.
pub fn dispatch_network_host() -> Option<i32> {
    let request = parse_request(&std::env::args_os().skip(1).collect::<Vec<_>>())?;
    // SAFETY: only static NUL-terminated literals reach either entry point.
    Some(unsafe {
        match request {
            HostRequest::Tun(action) => hacbox_mac_tun_service(action.as_ptr()),
            HostRequest::Transparent(action) => hacbox_transparent_main(action.as_ptr()),
            HostRequest::Invalid => 2,
        }
    })
}

/// Run only on explicit user action, on a worker thread. System approval may
/// require switching to System Settings while the parent UI remains responsive.
pub fn manage_transparent_proxy(install: bool) -> PlatformResult<()> {
    let mut child = Command::new(std::env::current_exe()?)
        .args([
            "--macos-transparent",
            if install { "install" } else { "uninstall" },
        ])
        .stdin(Stdio::null())
        .stdout(Stdio::null())
        .stderr(Stdio::piped())
        .spawn()?;
    let mut stderr = child.stderr.take().expect("piped stderr");
    let reader = std::thread::spawn(move || {
        let mut message = String::new();
        let _ = (&mut stderr).take(8192).read_to_string(&mut message);
        let _ = std::io::copy(&mut stderr, &mut std::io::sink());
        message
    });
    let started = Instant::now();
    loop {
        if let Some(status) = child.try_wait()? {
            if status.success() {
                return Ok(());
            }
            let msg = reader.join().unwrap_or_default();
            return Err(PlatformError::Other(if msg.trim().is_empty() {
                format!("HacBox network extension exited with {status}")
            } else {
                msg.trim().to_owned()
            }));
        }
        if started.elapsed() > Duration::from_secs(300) {
            let _ = child.kill();
            let _ = child.wait();
            return Err(PlatformError::Other(
                "Timed out waiting for network extension approval".into(),
            ));
        }
        std::thread::sleep(Duration::from_millis(100));
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn native_modes_are_exact_and_cannot_fall_through_to_the_gui() {
        let parse =
            |args: &[&str]| parse_request(&args.iter().map(OsString::from).collect::<Vec<_>>());
        assert_eq!(parse(&["--login"]), None);
        assert_eq!(
            parse(&["--macos-tun-service", "status"]),
            Some(HostRequest::Tun(c"status"))
        );
        assert_eq!(
            parse(&["--macos-transparent", "run"]),
            Some(HostRequest::Transparent(c"run"))
        );
        for args in [
            &["--macos-tun-service", "run"][..],
            &["--macos-transparent"],
            &["--macos-transparent", "install", "extra"],
            &["--macos-tun-service", "other"],
        ] {
            assert_eq!(parse(args), Some(HostRequest::Invalid));
        }
    }
}
