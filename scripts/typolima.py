#!/usr/bin/env python3
"""Typographic polish of the website with Typolima (https://typolima.80.cz).

    make typolima            # rewrite docs/lang/*.js, then docs/index.html and docs/404.html, in place
    make typolima ARGS=--check   # change nothing, fail if a file would change

Typolima works on HTML, not on JavaScript. The translations of the website live in docs/lang/<code>.js as
one `"key": "value",` line each (the values are HTML fragments), so this script wraps every value in a
<div data-k="key"> in a temporary HTML file, lets Typolima fix it with the language of the file and writes
the result back. Only the value lines of the dictionaries change; non-breaking spaces are written as
\\u00a0 / \\u202f so they stay visible in the source. The English default texts of docs/index.html are
copied from the polished lang/en.js, so `go test ./internal/docscheck` still finds them equal.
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
    # One pass does not always reach the end (after "for" gets its non-breaking space, "the" in "for the whole"
    # is only seen by the next pass), so run until the file stops changing.
    for _ in range(6):
        before = path.read_bytes()
        r = subprocess.run(["typolima", str(path), "--lang", lang, "--in-place", "--preserve-format"],
                           capture_output=True, text=True)
        if r.returncode != 0:
            sys.exit(f"typolima failed on {path}: {r.stderr or r.stdout}")
        if path.read_bytes() == before:
            return
    sys.exit(f"typolima does not settle on {path}")


def encode(s):
    # Keep the text readable (no \uXXXX for letters) but make the invisible spaces visible.
    return json.dumps(s, ensure_ascii=False).replace("\u00a0", "\\u00a0").replace("\u202f", "\\u202f")


def polish_dictionary(path, lang, tmp):
    lines = path.read_text(encoding="utf-8").split("\n")
    rows = [(i, LINE.match(l)) for i, l in enumerate(lines)]
    rows = [(i, m) for i, m in rows if m]
    page = pathlib.Path(tmp) / f"{lang}.html"
    page.write_text("<!doctype html><html><body>\n" + "\n".join(
        f'<div data-k="{i}">{json.loads(m.group(2))}</div>' for i, m in rows) + "\n</body></html>\n", encoding="utf-8")
    run_typolima(page, lang)
    fixed = dict(re.findall(r'^<div data-k="(\d+)">(.*)</div>$', page.read_text(encoding="utf-8"), re.M))
    if len(fixed) != len(rows):
        sys.exit(f"{path}: expected {len(rows)} values back from Typolima, got {len(fixed)}")
    for i, m in rows:
        lines[i] = m.group(1) + encode(fixed[str(i)]) + m.group(3)
    return "\n".join(lines)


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
            new = polish_dictionary(path, path.stem, tmp)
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
