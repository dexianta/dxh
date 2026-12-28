"""Build the GitHub Pages project site from the release's static file allowlist."""
import base64
import hashlib
import json
from pathlib import Path
import re
from zipfile import ZipFile

BASE = "/dxh/"
out = Path("dist/pages")
with ZipFile("dist/dxh-pwa.zip") as bundle:
    bundle.extractall(out)

# The gateway serves the sandbox launcher from its shared static assets.
(out / "icons/preview.html").write_bytes((Path(__file__).parent / "web/icons/preview.html").read_bytes())

manifest_file = out / "manifest.webmanifest"
manifest = json.loads(manifest_file.read_text())
for field in ("id", "scope", "start_url"):
    manifest[field] = BASE
for icon in manifest["icons"]:
    icon["src"] = BASE + icon["src"].lstrip("/")
manifest_file.write_text(json.dumps(manifest, indent=2) + "\n")

index = out / "index.html"
html = index.read_text()
html = html.replace('<html lang="en">', f'<html lang="en" data-app-base="{BASE}">')
html = html.replace('"/icons/', f'"{BASE}icons/').replace('"/manifest.webmanifest', f'"{BASE}manifest.webmanifest')
if 'data-app-base=' not in html or f'href="{BASE}manifest.webmanifest' not in html:
    raise ValueError("Missing Pages project path or manifest")

# Pages serves static files without the embedded server's HTTP headers.
scripts = re.findall(r"<script>(.*?)</script>", html, re.DOTALL)
if not scripts:
    raise ValueError("Missing mobile app scripts")
hashes = " ".join(
    "'sha256-" + base64.b64encode(hashlib.sha256(script.encode()).digest()).decode() + "'"
    for script in scripts
)
policy = (
    f"default-src 'none'; script-src 'self' {hashes} https://accounts.google.com/gsi/client; "
    "style-src 'self' 'unsafe-inline' https://accounts.google.com/gsi/style; "
    "font-src 'self'; img-src 'self' data: blob:; media-src 'self' blob: mediastream:; "
    "frame-src 'self' blob: https://accounts.google.com/gsi/; connect-src 'self' https: wss:; manifest-src 'self'; worker-src 'self'; base-uri 'none'; form-action 'none'"
)
headers = f'<meta name="referrer" content="no-referrer">\n<meta http-equiv="Content-Security-Policy" content="{policy}">'
index.write_text(html.replace('<head>', '<head>\n' + headers, 1))
