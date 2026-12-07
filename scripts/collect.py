#!/usr/bin/env python3
"""
GitHub 优质项目采集器
- 按 语言(language) × 方向(topic) 两个维度采集 GitHub TOP 项目
- 浅克隆(--depth 1)到本地，输出 manifest.json
- 支持无 Token 运行（自动限速到 Search API 未认证额度 10 次/分钟）
"""
import argparse
import json
import os
import shutil
import subprocess
import sys
import time
import urllib.request
import urllib.parse
import urllib.error
from concurrent.futures import ThreadPoolExecutor, as_completed
from pathlib import Path

# ============ 维度配置（可按需增删）============
# 语言维度：每个语言取 TOP N
LANGUAGES = [
    "python", "javascript", "typescript", "java", "go", "rust",
    "c", "cpp", "csharp", "kotlin", "swift", "ruby", "php",
    "scala", "shell",
]

# 方向维度：用 topic 限定，每个方向取 TOP N（与语言榜去重合并）
TOPICS = [
    "web-framework", "database", "distributed", "compiler",
    "microservices", "rpc", "machine-learning", "deep-learning",
    "llm", "observability", "devops", "ci-cd", "api-gateway",
    "proxy", "security", "editor", "game-engine", "mobile",
    "embedded", "blockchain", "kubernetes", "docker",
]

# 采集时过滤掉的明显不合适的仓库
MIN_STARS = 500          # 最少 star
MIN_PUSHED_YEAR = 2024   # 最近更新年份（避免死项目）

GITHUB_API = "https://api.github.com"


class GitHubClient:
    """带限速/重试的 GitHub API 客户端（支持无 Token）"""

    def __init__(self, token=None, min_interval=6.5):
        self.token = token
        self.min_interval = min_interval  # 未认证 Search API: 10次/分 ≈ 6s/次
        self._last = 0.0

    def _headers(self):
        h = {"Accept": "application/vnd.github+json",
             "User-Agent": "good-project-collector/1.0"}
        if self.token:
            h["Authorization"] = f"Bearer {self.token}"
        return h

    def _throttle(self):
        elapsed = time.time() - self._last
        if elapsed < self.min_interval:
            time.sleep(self.min_interval - elapsed)
        self._last = time.time()

    def get(self, url):
        for attempt in range(5):
            self._throttle()
            req = urllib.request.Request(url, headers=self._headers())
            try:
                with urllib.request.urlopen(req, timeout=30) as r:
                    return json.loads(r.read().decode())
            except urllib.error.HTTPError as e:
                if e.code == 403:  # rate limit
                    reset = e.headers.get("X-RateLimit-Reset")
                    wait = max(10, int(reset) - int(time.time()) if reset else 60)
                    print(f"  [rate limit] sleep {wait}s ...", flush=True)
                    time.sleep(wait)
                    continue
                print(f"  HTTP {e.code}: {url}", flush=True)
                return None
            except Exception as e:
                print(f"  error {e}, retry {attempt+1}/5", flush=True)
                time.sleep(5 * (attempt + 1))
        return None

    def search_repos(self, query, per_page=100):
        """搜索仓库，返回 items 列表"""
        items = []
        page = 1
        while len(items) < per_page and page <= 10:  # GitHub 最多 1000 条
            qs = urllib.parse.urlencode({
                "q": query, "sort": "stars", "order": "desc",
                "per_page": min(100, per_page - len(items)), "page": page,
            })
            data = self.get(f"{GITHUB_API}/search/repositories?{qs}")
            if not data or "items" not in data:
                break
            batch = data["items"]
            items.extend(batch)
            if len(batch) < 100:
                break
            page += 1
        return items[:per_page]


def is_valid_repo(r):
    """过滤条件"""
    if r.get("archived") or r.get("fork"):
        return False
    if r.get("stargazers_count", 0) < MIN_STARS:
        return False
    pushed = r.get("pushed_at", "")
    try:
        if int(pushed[:4]) < MIN_PUSHED_YEAR:
            return False
    except Exception:
        pass
    return True


def collect(client, top_n):
    """采集所有维度，去重合并"""
    seen = {}  # full_name -> repo dict(精简字段)
    counts = {"lang": 0, "topic": 0}

    # 语言榜
    for lang in LANGUAGES:
        print(f"[lang] {lang} TOP {top_n}", flush=True)
        q = f"language:{lang} stars:>={MIN_STARS}"
        for r in client.search_repos(q, per_page=top_n):
            if not is_valid_repo(r):
                continue
            key = r["full_name"].lower()
            if key not in seen:
                seen[key] = slim_repo(r, category="language")
                counts["lang"] += 1

    # 方向榜
    for topic in TOPICS:
        print(f"[topic] {topic} TOP {top_n}", flush=True)
        q = f"topic:{topic} stars:>={MIN_STARS}"
        for r in client.search_repos(q, per_page=top_n):
            if not is_valid_repo(r):
                continue
            key = r["full_name"].lower()
            if key not in seen:
                seen[key] = slim_repo(r, category="topic")
                counts["topic"] += 1

    print(f"\n采集完成: 语言榜 {counts['lang']} 个, 方向榜 {counts['topic']} 个, "
          f"去重后 {len(seen)} 个", flush=True)
    return list(seen.values())


def slim_repo(r, category):
    return {
        "full_name": r["full_name"],
        "name": r["name"],
        "owner": r["owner"]["login"],
        "description": r.get("description") or "",
        "language": r.get("language") or "",
        "stars": r["stargazers_count"],
        "forks": r["forks_count"],
        "size_kb": r.get("size", 0),
        "topics": r.get("topics") or [],
        "license": (r.get("license") or {}).get("spdx_id") or "",
        "html_url": r["html_url"],
        "clone_url": r["clone_url"],
        "default_branch": r.get("default_branch", "main"),
        "pushed_at": r.get("pushed_at", ""),
        "category": category,
    }


def _clone_one(r, repos_dir, mirror=""):
    name = r["full_name"].replace("/", "__")
    dest = repos_dir / name
    if dest.exists() and (dest / ".git").exists():
        return True
    # 镜像优先（国内更稳），直连兜底；低速自动断开避免卡死
    base = ["git", "-c", "http.lowSpeedLimit=1000", "-c", "http.lowSpeedTime=30"]
    urls = []
    if mirror:
        urls.append(mirror.rstrip("/") + "/" + r["full_name"] + ".git")
        urls.append(mirror.rstrip("/") + "/" + r["full_name"] + ".git")
    urls.append(r["clone_url"])  # 直连兜底
    last_err = ""
    for url in urls:
        cmd = base + ["clone", "--depth", "1", "--single-branch", url, str(dest)]
        try:
            subprocess.run(cmd, check=True, stdout=subprocess.DEVNULL,
                           stderr=subprocess.PIPE, timeout=240)
            return True
        except subprocess.CalledProcessError as e:
            last_err = e.stderr.decode(errors="ignore")[-150:]
        except subprocess.TimeoutExpired:
            last_err = "timeout"
        if dest.exists():
            shutil.rmtree(dest, ignore_errors=True)
        time.sleep(2)
    print(f"  FAIL {r['full_name']}: {last_err}", flush=True)
    return False


def write_skipped_doc(skipped, data_dir, max_size_mb):
    """将跳过的大仓库写入文档"""
    if not skipped:
        return
    path = Path(data_dir) / "skipped_large_repos.md"
    lines = [f"# 因体积超过 {max_size_mb}MB 而跳过克隆的仓库\n",
             f"共 {len(skipped)} 个，仅保留索引不下载源码。\n",
             "| 仓库 | 语言 | Stars | 体积(MB) | 描述 |",
             "|---|---|---:|---:|---|"]
    for r in sorted(skipped, key=lambda x: x["size_kb"], reverse=True):
        mb = r["size_kb"] // 1024
        desc = (r.get("description") or "").replace("|", "/").replace("\n", " ")
        lines.append(f"| [{r['full_name']}]({r['html_url']}) | {r.get('language','')} "
                     f"| {r['stars']:,} | {mb} | {desc} |")
    path.write_text("\n".join(lines) + "\n", encoding="utf-8")
    print(f"跳过文档已写入: {path}（{len(skipped)} 个大仓库）", flush=True)


def clone_repos(repos, repos_dir, concurrency=8, skip_existing=True, mirror="",
                max_size_mb=0, data_dir=None):
    """并发浅克隆所有仓库（直连 + 镜像兜底 + 失败重试）"""
    import random
    repos_dir = Path(repos_dir)
    repos_dir.mkdir(parents=True, exist_ok=True)

    # 按体积过滤：超过 max_size_mb 的跳过，写入文档
    if max_size_mb > 0:
        max_kb = max_size_mb * 1024
        to_clone = [r for r in repos if r.get("size_kb", 0) <= max_kb]
        skipped = [r for r in repos if r.get("size_kb", 0) > max_kb]
        print(f"体积过滤: 克隆 {len(to_clone)} 个, 跳过(>{max_size_mb}MB) {len(skipped)} 个",
              flush=True)
        if skipped and data_dir:
            write_skipped_doc(skipped, data_dir, max_size_mb)
        repos = to_clone

    # 随机打乱，避免超大仓库同时占满所有并发槽
    random.shuffle(repos)
    done = 0
    fail = 0
    total = len(repos)
    # 第一轮
    with ThreadPoolExecutor(max_workers=concurrency) as pool:
        futures = {pool.submit(_clone_one, r, repos_dir, mirror): r for r in repos}
        failed = []
        for i, fut in enumerate(as_completed(futures), 1):
            r = futures[fut]
            if fut.result():
                done += 1
            else:
                fail += 1
                failed.append(r)
            if i % 25 == 0 or i == total:
                print(f"  进度 {i}/{total}  成功 {done}  失败 {fail}", flush=True)
    # 失败重试一轮
    if failed:
        print(f"  重试 {len(failed)} 个失败仓库...", flush=True)
        retry_ok = 0
        with ThreadPoolExecutor(max_workers=max(2, concurrency // 2)) as pool:
            futures = {pool.submit(_clone_one, r, repos_dir, mirror): r for r in failed}
            for fut in as_completed(futures):
                if fut.result():
                    done += 1
                    fail -= 1
                    retry_ok += 1
        print(f"  重试成功 {retry_ok} 个", flush=True)
    print(f"克隆完成: 成功 {done}, 失败 {fail}", flush=True)


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--top", type=int, default=20, help="每个维度取 TOP N")
    ap.add_argument("--token", default=os.environ.get("GITHUB_TOKEN", ""),
                    help="GitHub PAT，可选")
    ap.add_argument("--data-dir", default=str(Path(__file__).resolve().parent.parent),
                    help="数据根目录（repos + manifest）")
    ap.add_argument("--clone-only", action="store_true",
                    help="仅克隆，重新使用已有的 manifest")
    ap.add_argument("--no-clone", action="store_true", help="只采集清单不克隆")
    ap.add_argument("--mirror", default="",
                    help="克隆失败时的兜底镜像前缀，如 https://gitclone.com/github.com")
    ap.add_argument("--max-size-mb", type=int, default=0,
                    help="跳过大于该体积(MB)的仓库，0=不限制；跳过的仓库写入文档")
    args = ap.parse_args()

    data_dir = Path(args.data_dir)
    data_dir.mkdir(parents=True, exist_ok=True)
    manifest_path = data_dir / "manifest.json"
    repos_dir = data_dir / "repos"

    if args.clone_only:
        if not manifest_path.exists():
            print(f"manifest 不存在: {manifest_path}", file=sys.stderr)
            sys.exit(1)
        repos = json.loads(manifest_path.read_text(encoding="utf-8"))
        repos.sort(key=lambda r: r["stars"], reverse=True)
        clone_repos(repos, repos_dir, mirror=args.mirror,
                    max_size_mb=args.max_size_mb, data_dir=str(data_dir))
        return

    client = GitHubClient(token=args.token or None)
    repos = collect(client, args.top)
    repos.sort(key=lambda r: r["stars"], reverse=True)

    manifest_path.write_text(
        json.dumps(repos, ensure_ascii=False, indent=2), encoding="utf-8")
    print(f"清单已写入: {manifest_path}", flush=True)

    if args.no_clone:
        return
    clone_repos(repos, repos_dir, mirror=args.mirror,
                max_size_mb=args.max_size_mb, data_dir=str(data_dir))


if __name__ == "__main__":
    main()
