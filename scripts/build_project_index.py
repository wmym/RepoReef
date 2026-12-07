#!/usr/bin/env python3
"""
项目摘要索引构建器（find_projects 工具的数据源）

输入: manifest.json (GitHub 元数据) + repos/*/README*
输出: data/projects.json

每项包含: 元数据 + README 正文摘要 + 章节标题列表，
供 zoekt-mcp 的 find_projects 工具做"找合适参考项目"的检索。
仅收录已克隆的仓库（未克隆的搜不到内容，无参考意义）。
"""
import json
import os
import re
import sys
from pathlib import Path

GP = Path(os.environ.get("GP_ROOT") or Path(__file__).resolve().parent.parent)
README_NAMES = ["README.md", "README.rst", "README.txt", "README",
                "readme.md", "Readme.md", "README.zh.md", "README-CN.md",
                "README.zh-CN.md", "README.cn.md"]

# badge / shield / HTML 注释等噪声行的特征
BADGE_RE = re.compile(r"^\s*(?:!\[[^\]]*\]\([^)]*\)|<img |<p align|<a href|<h\d |<div |</|\[!\[|!\[)(?:\s*)$")
HTML_TAG_RE = re.compile(r"<[^>]{1,200}>")

def find_readme(repo_dir: Path):
    for n in README_NAMES:
        p = repo_dir / n
        if p.is_file():
            return p
    # 大小写不敏感兜底
    for p in repo_dir.iterdir():
        if p.is_file() and p.name.lower().startswith("readme"):
            return p
    return None

def extract_readme(p: Path, max_chars=2500, max_sections=15):
    """提取 README 正文摘要 + 章节标题"""
    try:
        text = p.read_text(encoding="utf-8", errors="ignore")
    except Exception:
        return "", []
    lines = text.splitlines()
    body, sections = [], []
    in_code = False
    for ln in lines[:400]:
        s = ln.strip()
        if s.startswith("```"):
            in_code = not in_code
            continue
        if in_code:
            continue
        # 章节标题
        m = re.match(r"^#{1,3}\s+(.{2,80})", s)
        if m:
            t = m.group(1).strip()
            if t.lower() not in ("table of contents", "目录", "toc", "contents"):
                sections.append(t)
            body.append(s)
            continue
        # 跳过 badge/HTML 噪声行与空行
        if not s or BADGE_RE.match(s):
            continue
        body.append(s)
    excerpt = "\n".join(body)[:max_chars]
    excerpt = HTML_TAG_RE.sub(" ", excerpt)
    return excerpt.strip(), sections[:max_sections]

def main():
    manifest = json.loads((GP / "manifest.json").read_text(encoding="utf-8"))
    by_dir = {r["full_name"].replace("/", "__"): r for r in manifest}
    repos_dir = GP / "repos"
    out, no_readme = [], 0
    for d in sorted(repos_dir.iterdir()):
        if not d.is_dir():
            continue
        meta = by_dir.get(d.name)
        if not meta:
            continue
        rp = find_readme(d)
        if rp:
            excerpt, sections = extract_readme(rp)
        else:
            excerpt, sections = "", []
            no_readme += 1
        out.append({
            "full_name": meta["full_name"],
            "dir_name": d.name,
            "language": meta.get("language") or "",
            "stars": meta.get("stars", 0),
            "topics": meta.get("topics") or [],
            "license": meta.get("license") or "",
            "category": meta.get("category") or "",
            "description": meta.get("description") or "",
            "readme_excerpt": excerpt,
            "sections": sections,
        })
    dest = GP / "data" / "projects.json"
    dest.parent.mkdir(parents=True, exist_ok=True)
    dest.write_text(json.dumps(out, ensure_ascii=False), encoding="utf-8")
    print(f"项目摘要索引完成: {len(out)} 个项目（{no_readme} 个无 README）")
    print(f"输出: {dest} ({dest.stat().st_size // 1024} KB)")

if __name__ == "__main__":
    main()
