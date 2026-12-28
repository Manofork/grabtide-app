"""Fills in the generated files from internal/brand/brand.json.
Usage: brand.py <output folder for the extension>"""
import json, os, shutil, sys
root = os.path.join(os.path.dirname(os.path.abspath(__file__)), "..")
b = json.load(open(root + "/internal/brand/brand.json"))
out = sys.argv[1]
shutil.copytree(root + "/extension", out, dirs_exist_ok=True)
os.remove(out + "/manifest.template.json")
t = open(root + "/extension/manifest.template.json").read()
for k, v in {"@NAME@": b["name"], "@VERSION@": b["version"], "@KEY@": b["extensionKey"]}.items():
    t = t.replace(k, v)
json.loads(t)
open(out + "/manifest.json", "w").write(t)
open(out + "/brand.js", "w").write(f"export const NAME = {json.dumps(b['name'])};\nexport const HOST = {json.dumps(b['host'])};\n")
