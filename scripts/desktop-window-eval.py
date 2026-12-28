"""Verify the packaged Windows app with system PATH only, with and without WebView2.

The installer and shell run in isolated self-check mode. No real profile, default
browser, repair installer or public network entry is opened. Keep the extraction
and UI evidence under .local for follow-up checks, including on failure.
"""
import argparse
import json
import os
from pathlib import Path
import shutil
import subprocess
import tempfile
import time


def progress(out, mode, started):
    installed = list(out.glob("Rhyaxon-Installer-Test-*"))
    count = sum(len(files) for root in installed for _, _, files in os.walk(root))
    stage = "unpacking" if any(".install-" in p.name for p in installed) else (
        "desktop" if installed or mode == "browser" else "setup")
    proof = [p.name for p in out.iterdir() if p.suffix in (".json", ".png")]
    print(f"{mode} progress {time.monotonic()-started:.0f}s: {stage}, "
          f"{count} files, evidence {proof}", flush=True)
    return stage, count, tuple(proof)


def self_check(exe, out, env, mode):
    started = changed = time.monotonic()
    previous = None
    with subprocess.Popen([exe, "--self-check"], cwd=out, env=env) as proc:
        try:
            while True:
                try:
                    code = proc.wait(timeout=15)
                    break
                except subprocess.TimeoutExpired:
                    state = progress(out, mode, started)
                    now = time.monotonic()
                    if state != previous:
                        previous, changed = state, now
                    if now - changed > 105 or now - started > 600:
                        if os.environ.get("GITHUB_ACTIONS"):
                            subprocess.run(["pwsh", "-NoProfile", "-Command",
                                            "Get-Process Rhyaxon*,WerFault -ErrorAction SilentlyContinue | "
                                            "Select-Object Name,Id,CPU,Responding,MainWindowTitle"],
                                           timeout=15)
                        raise SystemExit(f"{mode} check stalled. Inspect {out}")
        finally:
            if proc.poll() is None:
                proc.kill()
            progress(out, mode, started)
            for name in ("install-failure.log", "failure.log"):
                for log in out.rglob(name):
                    print(log.read_text(encoding="utf-8-sig", errors="replace")[-1800:], flush=True)
    if code:
        raise SystemExit(f"{mode} check exited {code}. Inspect {out}")


def check(exe, out, mode):
    out.mkdir()
    env = os.environ.copy()
    # Test the packaged tools rather than those supplied by a developer shell.
    windows = Path(env["SYSTEMROOT"])
    env.update(PATH=os.pathsep.join(map(str, (windows / "System32", windows))),
               TEMP=str(out), TMP=str(out), RHYAXON_TEST_KEEP="1",
               RHYAXON_TEST_CAPTURE=str(out), RHYAXON_TEST_EXPECT=mode)
    for key in ("DOTNET_ROOT", "DOTNET_ROOT_X64", "DOTNET_ROOT_X86", "DOTNET_ROOT(x86)"):
        env[key] = str(out / "no-system-dotnet")
    env["DOTNET_MULTILEVEL_LOOKUP"] = "0"
    env["DOTNET_BUNDLE_EXTRACT_BASE_DIR"] = str(out / "runtime")
    env.pop("WEBVIEW2_BROWSER_EXECUTABLE_FOLDER", None)
    if mode == "browser":
        empty = out / "empty-runtime"
        empty.mkdir()
        env["WEBVIEW2_BROWSER_EXECUTABLE_FOLDER"] = str(empty)
    self_check(exe, out, env, mode)
    if mode == "embedded" or (mode == "auto" and (out / "metrics.json").is_file()):
        metrics = json.loads((out / "metrics.json").read_text(encoding="utf-8-sig"))
        if not (out / "enroll.png").stat().st_size or metrics["doc"] > metrics["width"]:
            raise SystemExit(f"Enrollment page missing or overflows. Inspect {out}")
    else:
        proof = json.loads((out / "fallback.json").read_text(encoding="utf-8-sig"))
        if proof["mode"] != "browser" or not proof["loopback"] or not proof["reason"]:
            raise SystemExit(f"Missing loopback fallback proof. Inspect {out}")
        print(f"Fallback confirmed: {proof['reason']}, loopback OK", flush=True)
    print(f"OK {mode} -> {out}", flush=True)


def main():
    root = Path(__file__).resolve().parents[1] / ".local"
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--installer", type=Path,
                        default=root / "clients/windows-amd64/Rhyaxon-Setup-x64.exe")
    parser.add_argument("--browser-only", action="store_true",
                        help="Run just the fallback check on a host without WebView2")
    parser.add_argument("--release", action="store_true",
                        help="Also test offline npm and the built-in toolchain on a clean runner")
    args = parser.parse_args()
    if os.name != "nt":
        parser.error("Run on Windows x64")
    installer = args.installer.resolve(strict=True)
    root.mkdir(exist_ok=True)
    work = Path(tempfile.mkdtemp(prefix="wv-", dir=root))
    print(f"Evidence: {work}", flush=True)
    if args.browser_only:
        check(installer, work / "browser", "browser")
        return
    check(installer, work / "embedded", "auto" if args.release else "embedded")
    apps = list((work / "embedded").glob("Rhyaxon-Installer-Test-*/**/Rhyaxon.exe"))
    if len(apps) != 1:
        raise SystemExit(f"Expected one isolated installation under {work / 'embedded'}")
    # Some hosts still launch the installed runtime with an empty WebView2
    # folder override. Use a separate copy without the native loader so this
    # negative test cannot silently exercise the embedded window again.
    app = apps[0].parent
    if not (app / "WebView2Loader.dll").is_file():
        raise SystemExit("Native WebView2 loader missing from the full package")
    bare = work / "no-loader"
    bare.mkdir()
    for name in ("Rhyaxon.exe", "rhyaxon-node.exe"):
        shutil.copyfile(app / name, bare / name)
    # Initializing the isolated workspace uses the bundled Git even offline.
    shutil.copytree(app / "Tools/git", bare / "Tools/git")
    check(bare / "Rhyaxon.exe", work / "browser", "browser")
    if args.release:
        import sys
        if (app / "team-entry").exists():
            raise SystemExit("Private network entry in public installer")
        tools = app / "Tools"
        env = {**os.environ, "PATH": os.pathsep.join([os.environ["SystemRoot"] + r"\System32",
                                                       os.environ["SystemRoot"]]),
               "GOENV": "off", "GOWORK": "off", "GOTOOLCHAIN": "local", "GOPROXY": "off"}
        for key in ("GOROOT", "GOFLAGS", "PYTHONHOME", "PYTHONPATH"):
            env.pop(key, None)
        for exe in ("go", "rhyaxon-go"):
            subprocess.run([tools / ("go/bin/" + exe + ".exe"), "version"], env=env,
                           cwd=work, check=True, timeout=30)
        subprocess.run([tools / "python/python.exe", "-I", "-c",
                        "import unittest, json, sqlite3, ssl, sys; print(sys.version)"],
                       env=env, cwd=work, check=True, timeout=30)
        subprocess.run([sys.executable, Path(__file__).with_name("desktop-mcp-eval.py"), app],
                       check=True, timeout=180)


if __name__ == "__main__":
    main()
