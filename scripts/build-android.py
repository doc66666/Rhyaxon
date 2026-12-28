"""Build the first-party Android client with official Android build-tools and JDK 17+."""
import argparse
import hashlib
import os
import pathlib
import secrets
import shutil
import subprocess
import tempfile
import zipfile
from urllib.parse import urlsplit

P = pathlib.Path
ROOT = P(__file__).resolve().parents[1]
LAB = ROOT / ".local" / "android-lab"
SRC = ROOT / "android" / "app" / "src" / "main"
OUT = ROOT / ".local" / "clients" / "android"
SITE = ROOT / ".local" / "tonight-server"
opts = argparse.ArgumentParser(description=__doc__)
opts.add_argument("--origin", help="Exact HTTPS base URL for the phone gateway, without a path.")
opts.add_argument("--cert", type=P, default=SITE / "mobile.crt", help="Public gateway certificate (PEM)")
opts.add_argument("--sdk", type=P, default=LAB / "sdk")
args = opts.parse_args()
platform = args.sdk.resolve() / "platforms" / "android-36" / "android.jar"
tools = args.sdk.resolve() / "build-tools" / "36.0.0"
exe = ".exe" if os.name == "nt" else ""
if not platform.is_file() or not (tools / ("aapt2" + exe)).is_file():
    raise SystemExit("Provide --sdk with Android platform 36 and build-tools 36.0.0.")
def gateway():
    origin = args.origin
    if not origin:
        gateway_host = os.environ.get("RHYAX_LAB_SSH") or "rhyaxon-gateway"
        config = subprocess.check_output(["ssh", "-G", "--", gateway_host], stderr=subprocess.DEVNULL, text=True)
        origin = "https://" + next(x.split()[1] for x in config.splitlines() if x.startswith("hostname ")) + ":49286"
    u = urlsplit(origin)
    if (not u.hostname or u.scheme != "https" or u.username is not None or u.password is not None
            or u.path or u.query or u.fragment or u.port == 0 or origin != "https://" + u.netloc
            or not origin.isascii() or any(c.isspace() for c in origin)):
        raise SystemExit("Use an HTTPS origin only")
    import ssl
    pem = args.cert.read_text("ascii").strip()
    if pem.count("-----BEGIN ") != 1 or "PRIVATE" in pem:
        raise SystemExit("Expected exactly one PUBLIC certificate")
    der = ssl.PEM_cert_to_DER_cert(pem)
    print("Gateway public certificate SHA256:", hashlib.sha256(der).hexdigest())
    return origin, der

origin, der = gateway()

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
    aapt = tools / ("aapt2" + exe)
    link = [aapt, "link", "-o", "unsigned.apk", "-I", platform, "--manifest", "AndroidManifest.xml", "--java", "gen"]
    (wd / "assets").mkdir()
    (wd / "assets" / "gateway.der").write_bytes(der)
    (wd / "assets" / "origin.txt").write_text(origin, "ascii")
    # Compile the same graphs, motion and typography as the desktop workbench.
    studio = wd / "assets" / "studio"
    studio.mkdir()
    run("node", ROOT / "scripts" / "bundle-handset.mjs", studio)
    for asset in ["handset.html", "handset.css", "style.css", "station.css", "shell.css"]:
        shutil.copyfile(ROOT / "web" / asset, studio / asset)
    for asset in ["jetbrains-mono.woff2","jetbrains-mono-OFL.txt","noto-sans-sc.woff2","noto-sans-sc-OFL.txt"]:
        shutil.copyfile(ROOT / "assets" / asset, studio / asset)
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
