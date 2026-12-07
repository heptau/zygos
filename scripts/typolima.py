#!/usr/bin/env python3
"""Typographic polish of the website with Typolima (https://typolima.80.cz), version 1.4.0 or newer.

    make typolima            # rewrite docs/lang/*.js, then docs/index.html and docs/404.html, in place
    make typolima ARGS=--check   # change nothing, fail if a file would change

Typolima fixes the translation dictionaries docs/lang/<code>.js directly (since 1.4.0 it understands JavaScript:
the values of object properties are polished, keys and code are left alone), with the language of the file name.
Non-breaking spaces are written as \\u00a0 / \\u202f so they stay visible in the source. The English default texts of
docs/index.html are copied from the polished lang/en.js, so `go test ./internal/docscheck` still finds them equal.
The script is idempotent: running it again changes nothing.
"""
import json
import pathlib
import re
import shutil
import subprocess
import sys
import tempfile

DOCS = pathlib.Path(__file__).resolve().parent.parent / "docs"
LINE = re.compile(r'^(\t"[^"\n]+": )(".*?")(,?)$')
PAGES = {"404.html": "en"}  # Typolima edits these directly; index.html is synchronised from lang/en.js instead


def run_typolima(path, lang):
    r = subprocess.run(["typolima", str(path), "--lang", lang, "--in-place", "--preserve-format"],
                       capture_output=True, text=True)
    if r.returncode != 0:
        sys.exit(f"typolima failed on {path}: {r.stderr or r.stdout}")


def polish_dictionary(path, tmp):
    """Polish a copy of one dictionary in the temporary directory and return the new text."""
    work = pathlib.Path(tmp) / path.name
    shutil.copy(path, work)
    run_typolima(work, path.stem)
    return work.read_text(encoding="utf-8")


def english_values(dictionary_text):
    values = {}
    for line in dictionary_text.split("\n"):
        m = re.match(r'^\t"([^"\n]+)": (".*?"),?$', line)
        if m:
            values[m.group(1)] = json.loads(m.group(2))
    return values


def sync_index(html, en):
    """Copy the polished English texts of lang/en.js into the default texts of index.html.

    Typolima treats a whole page a little differently from the fragments of a dictionary (it left the apostrophes
    straight, for one), and docscheck demands that both say the same, so the dictionary is the source of truth.
    """
    def element(m):
        key = m.group(3)
        return m.group(1) + en[key] + m.group(5) if key in en else m.group(0)
    html = re.sub(r'(<(\w+)\b[^>]*\sdata-t="([^"]+)"[^>]*>)(.*?)()(?=</\2>)', element, html, flags=re.S)

    def attribute(m):
        key = m.group(2)
        return m.group(0) if key not in en else re.sub(r'(\s%s=")[^"]*(")' % m.group(3), lambda a: a.group(1) + en[key].replace('"', "&quot;") + a.group(2), m.group(0))
    for data_attr, attr in (("data-t-alt", "alt"), ("data-t-title", "title")):
        html = re.sub(r'<\w+\b[^>]*\s%s="([^"]+)"[^>]*>' % data_attr,
                      lambda m: re.sub(r'(\s%s=")[^"]*(")' % attr, lambda a: a.group(1) + en[m.group(1)].replace('"', "&quot;") + a.group(2), m.group(0)) if m.group(1) in en else m.group(0), html)
    for key, pattern in (("meta.title", r'(<title>)[^<]*(</title>)'),
                         ("meta.title", r'(<meta property="og:title" content=")[^"]*(")'),
                         ("meta.title", r'(<meta name="twitter:title" content=")[^"]*(")'),
                         ("meta.description", r'(<meta name="description" content=")[^"]*(")'),
                         ("meta.description", r'(<meta property="og:description" content=")[^"]*(")'),
                         ("meta.description", r'(<meta name="twitter:description" content=")[^"]*(")')):
        html = re.sub(pattern, lambda m: m.group(1) + en[key] + m.group(2), html)
    return html


def main():
    check = "--check" in sys.argv[1:]
    if not shutil.which("typolima"):
        sys.exit("typolima is not installed: brew install heptau/tap/typolima")
    version = subprocess.run(["typolima", "--version"], capture_output=True, text=True).stdout.split()[-1]
    if tuple(int(x) for x in re.findall(r"\d+", version)[:3]) < (1, 4, 0):
        sys.exit(f"typolima {version} cannot polish JavaScript, need 1.4.0 or newer: brew upgrade typolima")
    changed = []
    with tempfile.TemporaryDirectory() as tmp:
        work = pathlib.Path(tmp)
        for name, lang in PAGES.items():
            src = DOCS / name
            dst = work / name
            shutil.copy(src, dst)
            run_typolima(dst, lang)
            if dst.read_bytes() != src.read_bytes():
                changed.append(src)
                if not check:
                    shutil.copy(dst, src)
        en = {}
        for path in sorted((DOCS / "lang").glob("*.js")):
            new = polish_dictionary(path, tmp)
            if path.stem == "en":
                en = english_values(new)
            if new != path.read_text(encoding="utf-8"):
                changed.append(path)
                if not check:
                    path.write_text(new, encoding="utf-8")
        index = DOCS / "index.html"
        old = index.read_text(encoding="utf-8")
        new = sync_index(old, en)
        if new != old:
            changed.append(index)
            if not check:
                index.write_text(new, encoding="utf-8")
    for p in changed:
        print(("would change " if check else "changed ") + str(p.relative_to(DOCS.parent)))
    print(f"{len(changed)} file(s) {'would change' if check else 'changed'}")
    if check and changed:
        sys.exit(1)


main()
