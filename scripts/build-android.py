"""Build the first-party Android client with official Android build-tools and JDK 17+."""
import argparse
import hashlib
import json
import os
import pathlib
import secrets
import shutil
import subprocess
import tempfile
import xml.etree.ElementTree as ET
import zipfile

P = pathlib.Path
ROOT = P(__file__).resolve().parents[1]
LAB = ROOT / ".local" / "android-lab"
SRC = ROOT / "android" / "app" / "src" / "main"
OUT = ROOT / ".local" / "clients" / "android"
opts = argparse.ArgumentParser(description=__doc__)
opts.add_argument("--sdk", type=P, default=LAB / "sdk")
opts.add_argument("--runtime-root", type=P, help="Checkout of the shared 0.8.1 release")
args = opts.parse_args()
def version(root):
    return ET.parse(root / "desktop/windows/Rhyaxon.csproj").findtext(".//Version")
RUNTIME = (args.runtime_root or (ROOT if version(ROOT) == "0.8.1" else ROOT / ".local/crossnet/src")).resolve()
if not all((RUNTIME / f).is_file() for f in ("cmd/rhyax/execution_device.go", "cmd/rhyax/delivery_health.go", "web/src/map-update.ts")) or version(RUNTIME) != "0.8.1":
    raise SystemExit("Provide --runtime-root pointing to a v0.8.1 source checkout.")
VERSION = version(RUNTIME)
print("Android + shared runtime", VERSION, RUNTIME, flush=True)
platform = args.sdk.resolve() / "platforms" / "android-36" / "android.jar"
tools = args.sdk.resolve() / "build-tools" / "36.0.0"
exe = ".exe" if os.name == "nt" else ""
if not platform.is_file() or not (tools / ("aapt2" + exe)).is_file():
    raise SystemExit("Provide --sdk with Android platform 36 and build-tools 36.0.0.")
OUT.mkdir(exist_ok=True, parents=True)
keys = LAB / "signing"
keys.mkdir(exist_ok=True, parents=True, mode=0o700)
store, secret = keys / "trial.p12", keys / "trial.password"
env = dict(os.environ)
if not store.exists() and not secret.exists():
    secret.write_text(secrets.token_hex(32), "ascii")
    secret.chmod(0o600)
if not secret.exists():
    raise SystemExit("No signing secret. Restore the original signing configuration to sign upgrades.")
env["RHYAXON_SIGN_LOCAL"] = secret.read_text("ascii").strip()
if not store.is_file():
    subprocess.run(["keytool", "-genkeypair", "-keystore", store, "-storetype", "PKCS12",
                    "-storepass:env", "RHYAXON_SIGN_LOCAL", "-alias", "trial", "-keyalg", "RSA",
                    "-keysize", "3072", "-validity", "3650", "-dname", "CN=Rhyaxon Lab"], env=env, check=True)

with tempfile.TemporaryDirectory(prefix="compile-", dir=LAB) as work:
    wd = P(work)
    def run(*cmd):
        subprocess.run(cmd, cwd=wd, check=True)
    src = SRC
    shutil.copyfile(src / "AndroidManifest.xml", wd / "AndroidManifest.xml")
    # Only the Android build uses the stdio entry point. Shared Go sources stay untouched.
    overlay = wd / "overlay.json"
    replacements = {str(RUNTIME / "cmd/rhyax" / src.name): str(src) for src in
                    [ROOT / "android/node/main.go", *(ROOT / "android/node").glob("handset_*_android.go")]}
    if RUNTIME != ROOT:
        for source in (ROOT / "internal/rhyax").glob("handset*_android.go"):
            replacements[str(RUNTIME / "internal/rhyax" / source.name)] = str(source)
    for source in (ROOT / "android/mesh").glob("handset*_android.go"):
        replacements[str(RUNTIME / "internal/mesh" / source.name)] = str(source)
    # Reuse signed desk sync, verification and plan conversation code without
    # opening a worker. Only the Android build changes these storage adapters.
    for name, old, new in [
        ("desk_delivery.go", "s.engine.ImportStepCopy(p.ID, data, v.Digest)", "handsetImport(s, p, id, v, data)"),
        ("desk_copy.go", "s.engine.ReadStepFiles(v.Folder, v.Files, v.Digest)", "handsetRelay(s, v)"),
        ("plan_chat.go", "s.engine.SyncPlanTurn(", "syncHandsetTurn(s, "),
    ]:
        source = RUNTIME / "cmd/rhyax" / name
        body = source.read_text("utf-8")
        if body.count(old) != 1:
            raise SystemExit(f"Review Android storage binding in {name}")
        if name == "desk_delivery.go":
            compact = "p = portablePlan(full)"
            if body.count(compact) != 1:
                raise SystemExit("Review Android full receipt reconciliation")
            body = body.replace(compact, "p = handsetRestore(s, portablePlan(full))")
        adapted = wd / name
        adapted.write_text(body.replace(old, new), encoding="utf-8")
        replacements[str(source)] = str(adapted)
    overlay.write_text(json.dumps({"Replace": replacements}), "utf-8")
    node = wd / "libhandset.so"
    # Pion uses anet v0.0.5 on Android for network interface enumeration.
    # Its IPv6 zone cache binding requires the Go 1.23+ linkname option.
    subprocess.run(["go","build","-trimpath","-tags=mesh","-overlay",overlay,
                    "-ldflags=-s -w -checklinkname=0","-o",node,"./cmd/rhyax"],
                   cwd=RUNTIME,env=dict(os.environ, GOOS="android", GOARCH="arm64", CGO_ENABLED="0"),check=True)
    aapt = tools / ("aapt2" + exe)
    link = [aapt, "link", "-o", "unsigned.apk", "-I", platform, "--manifest", "AndroidManifest.xml", "--java", "gen", "--version-name", VERSION]
    (wd / "assets").mkdir()
    # Compile the same graphs, motion and typography as the desktop workbench.
    studio = wd / "assets" / "studio"
    studio.mkdir()
    # Compile the matching shared UI, with Android entry points only.
    web = wd / "source/web"
    shutil.copytree(RUNTIME / "web", web)
    (wd / "source/assets").mkdir(parents=True)
    for asset in (RUNTIME / "assets").glob("*.svg"):
        shutil.copyfile(asset, wd / "source/assets" / asset.name)
    for source in (ROOT / "web/src").glob("handset*.ts"):
        shutil.copyfile(source, web / "src" / source.name)
    run("node", ROOT / "scripts" / "bundle-handset.mjs", studio, web / "src/handset.ts")
    for asset in ["handset.html", "handset.css", "style.css", "station.css", "shell.css"]:
        shutil.copyfile((ROOT / "web" if asset.startswith("handset") else web) / asset, studio / asset)
    for asset in ["jetbrains-mono.woff2","jetbrains-mono-OFL.txt","noto-sans-sc.woff2","noto-sans-sc-OFL.txt"]:
        shutil.copyfile(RUNTIME / "assets" / asset, studio / asset)
    shutil.copytree(src / "res", wd / "res")
    run(aapt, "compile", "--dir", "res", "-o", "res.zip")
    link += ["-A", "assets", "res.zip"]
    run(*link)
    sources = list((src / "java").rglob("*.java")) + list((wd / "gen").rglob("*.java"))
    (wd / "classes").mkdir()
    (wd / "dex").mkdir()
    boot = os.pathsep.join([str(tools / "core-lambda-stubs.jar"), str(platform)])
    run("javac", "-encoding", "UTF-8", "-source", "8", "-target", "8", "-Xlint:-options", "-bootclasspath", boot,
        "-d", "classes", *sources)
    run("jar", "cf", "app.jar", "-C", "classes", ".")
    run("java", "-cp", tools / "lib" / "d8.jar", "com.android.tools.r8.D8", "--release",
        "--min-api", "29", "--lib", platform, "--output", "dex", "app.jar")
    with zipfile.ZipFile(wd / "unsigned.apk", "a", compression=zipfile.ZIP_DEFLATED) as apk:
        apk.write(node, "lib/arm64-v8a/libhandset.so")
        for dex in (wd / "dex").glob("*.dex"):
            apk.write(dex, dex.name)
    run(tools / ("zipalign"+exe), "-f", "-p", "4", "unsigned.apk", "aligned.apk")
    signer = ["java", "-jar", tools / "lib" / "apksigner.jar"]
    subprocess.run(signer + ["sign", "--ks", store, "--ks-pass", "env:RHYAXON_SIGN_LOCAL",
                             "--out", "signed.apk", "aligned.apk"], env=env, check=True, cwd=wd)
    run(*signer, "verify", "--verbose", "signed.apk")
    target = OUT / "Rhyaxon-Android.apk"
    shutil.copyfile(wd / "signed.apk", target)
    checksum = hashlib.sha256(target.read_bytes()).hexdigest()
    target.with_suffix(".sha256").write_text(checksum + "  " + target.name + "\n", "ascii")
    print(target, checksum)
