"""核对线上博客：git 里已到发布日的文章，是否都出现在 aijobrisk.com 的博客 sitemap 里。

由 GitHub Actions 每天跑（blog-autopublish.yml）。失败时 job 标红，GitHub 给仓库所有者发邮件。
它不依赖服务器上的任何配置，所以能抓到服务器自己发现不了的问题：例如 2026-11 博客镜像被误删，
博客空白了 33 天才被发现。

只用标准库。用法：python ops/check-live-blog.py [--site https://aijobrisk.com]
退出码：0 正常｜1 有文章缺失或站点打不开
"""
import argparse
import datetime as dt
import json
import os
import re
import sys
import time
import urllib.request

ROOT = os.path.abspath(os.path.join(os.path.dirname(__file__), ".."))
INDEX = os.path.join(ROOT, "aijobrisk-go", "data", "blog", "index.json")


def fetch(url):
    # 加时间戳参数绕过 Cloudflare 缓存，看到的就是源站当前状态。
    sep = "&" if "?" in url else "?"
    req = urllib.request.Request(url + sep + "check=" + str(int(time.time())),
                                 headers={"User-Agent": "aijobrisk-live-check/1 (+github-actions)"})
    with urllib.request.urlopen(req, timeout=30) as r:
        return r.status, r.read().decode("utf-8", "replace")


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--site", default="https://aijobrisk.com")
    a = ap.parse_args()
    site = a.site.rstrip("/")

    today = dt.datetime.now(dt.timezone.utc).date().isoformat()
    with open(INDEX, encoding="utf-8") as f:
        posts = json.load(f).get("posts", [])
    # 今天发布的不查：服务器每 10 分钟才同步一次，Cloudflare 也可能还缓存着旧 sitemap。
    expected = sorted(p["slug"] for p in posts if p.get("published_at") and p["published_at"] < today)

    try:
        status, xml = fetch(site + "/sitemap-blog.xml")
    except Exception as e:  # 站点打不开本身就是要告警的情况
        print("::error title=Live blog check: site unreachable::%s/sitemap-blog.xml: %s" % (site, e))
        return 1
    live = set(re.findall(r"<loc>[^<]*/blog/([a-z0-9-]+)</loc>", xml))
    missing = [s for s in expected if s not in live]

    print("posts in git published before %s: %d | on live sitemap: %d | missing: %d"
          % (today, len(expected), len(live & set(expected)), len(missing)))
    if not missing:
        # 抽查一篇最新文章的页面，确认不只是 sitemap 对得上。
        newest = max((p for p in posts if p["slug"] in expected), key=lambda p: p["published_at"], default=None)
        if newest:
            try:
                st, _ = fetch(site + "/blog/" + newest["slug"])
            except Exception as e:
                st = str(e)
            print("newest post /blog/%s -> %s" % (newest["slug"], st))
            if st != 200:
                print("::error title=Live blog check: newest post not reachable::/blog/%s returned %s"
                      % (newest["slug"], st))
                return 1
        return 0

    head = ", ".join(missing[:8]) + (" …" if len(missing) > 8 else "")
    print("::error title=Live blog check: %d of %d posts missing on %s::Missing: %s. "
          "On the server check journalctl -u aijobrisk-go | grep blog and /var/log/blog-pull.log; "
          "if the mirror is gone run ops/blog-pull.sh --init <repo> then --force."
          % (len(missing), len(expected), site, head))
    return 1


if __name__ == "__main__":
    sys.exit(main())
