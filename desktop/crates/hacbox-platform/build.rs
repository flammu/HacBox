//! Link the tiny Service Management / System Extensions entry points into the
//! containing app. macOS requires these calls to originate in the signed host.
use std::env;
use std::path::PathBuf;
use std::process::Command;

fn main() {
    if env::var("CARGO_CFG_TARGET_OS").as_deref() != Ok("macos") {
        return;
    }
    assert_eq!(
        env::var("CARGO_CFG_TARGET_ARCH").as_deref(),
        Ok("aarch64"),
        "HacBox for macOS requires an Apple Silicon target"
    );
    let out = PathBuf::from(env::var_os("OUT_DIR").unwrap());
    let mut archive = Command::new("xcrun");
    archive
        .args(["libtool", "-static", "-o"])
        .arg(out.join("libhacbox_host.a"));
    let root = PathBuf::from("../../installer/macos");
    println!("cargo:rerun-if-changed=../../../core-daemon/internal/mactun/signing_darwin.h");
    println!("cargo:rerun-if-changed=../../installer/macos/transparent");
    for file in ["tun_service.m", "transparent/Host.m", "update_host.m"] {
        let source = root.join(file);
        let obj = out.join(source.file_stem().unwrap()).with_extension("o");
        println!("cargo:rerun-if-changed={}", source.display());
        let status = Command::new("xcrun")
            .args([
                "--sdk",
                "macosx",
                "clang",
                "-target",
                "arm64-apple-macos13.0",
                "-fobjc-arc",
                "-fblocks",
                "-fmodules",
                "-O2",
                "-c",
            ])
            .arg(format!(
                "-fmodules-cache-path={}",
                out.join("clang-modules").display()
            ))
            .arg(&source)
            .arg("-o")
            .arg(&obj)
            .status()
            .expect("launch macOS clang");
        assert!(status.success(), "failed to compile {file}");
        archive.arg(obj);
    }
    assert!(archive.status().expect("launch libtool").success());
    println!("cargo:rustc-link-search=native={}", out.display());
    println!("cargo:rustc-link-lib=static=hacbox_host");
    for framework in [
        "Foundation",
        "CoreFoundation",
        "AppKit",
        "Security",
        "ServiceManagement",
        "SystemExtensions",
        "NetworkExtension",
        "Network",
    ] {
        println!("cargo:rustc-link-lib=framework={framework}");
    }
}
