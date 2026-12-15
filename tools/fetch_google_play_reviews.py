#!/usr/bin/env python3
"""抓取 Google Play 评论并导出 CSV（google-play-scraper==1.4.0）。

用法示例：
    pip install google-play-scraper==1.4.0

    # 默认：语言 en / 地区 us / 按最新排序，抓全部评论
    python tools/fetch_google_play_reviews.py com.openai.chatgpt

    # 只抓 500 条，中文（zh）、中国区，按评分排序
    python tools/fetch_google_play_reviews.py com.openai.chatgpt \
        --lang zh --country cn --sort RATING --max-reviews 500 \
        -o reviews_chatgpt.csv

    # 只看 1 星差评
    python tools/fetch_google_play_reviews.py com.openai.chatgpt \
        --filter-score-with 1 --max-reviews 100
"""

import argparse
import csv
import sys
import time

from google_play_scraper import reviews
from google_play_scraper import Sort

CSV_FIELDS = [
    "reviewId",
    "userName",
    "score",
    "content",
    "at",
    "thumbsUpCount",
    "appVersion",
    "reviewCreatedVersion",
    "replyContent",
    "repliedAt",
    "userImage",
]


def parse_args(argv=None):
    parser = argparse.ArgumentParser(description="抓取 Google Play 评论并导出 CSV")
    parser.add_argument("app_id", help="应用包名，如 com.openai.chatgpt")
    parser.add_argument(
        "-o", "--output",
        default=None,
        help="输出 CSV 路径（默认：<app_id>_reviews.csv）",
    )
    parser.add_argument("--lang", default="en", help="语言，如 en / zh（默认 en）")
    parser.add_argument("--country", default="us", help="地区，如 us / cn（默认 us）")
    parser.add_argument(
        "--sort",
        default="NEWEST",
        choices=["NEWEST", "RATING", "HELPFULNESS"],
        help="排序方式（默认 NEWEST）",
    )
    parser.add_argument(
        "--max-reviews", type=int, default=0,
        help="最多抓取条数，0 = 抓全部（默认 0）",
    )
    parser.add_argument(
        "--page-size", type=int, default=200,
        help="每页条数，接口上限约 200（默认 200）",
    )
    parser.add_argument(
        "--sleep-ms", type=int, default=250,
        help="分页间隔毫秒，降低被限流概率（默认 250）",
    )
    parser.add_argument(
        "--filter-score-with", type=int, default=None, choices=[1, 2, 3, 4, 5],
        help="只保留指定评分的评论，如 1 = 只抓 1 星",
    )
    return parser.parse_args(argv)


def flatten(item):
    row = {}
    for field in CSV_FIELDS:
        value = item.get(field)
        if hasattr(value, "isoformat"):
            value = value.isoformat(sep=" ")
        if value is None:
            value = ""
        row[field] = value
    return row


def main(argv=None):
    args = parse_args(argv)
    if args.max_reviews < 0:
        print("--max-reviews 不能为负数", file=sys.stderr)
        return 2

    output = args.output or f"{args.app_id}_reviews.csv"
    page_size = max(1, min(args.page_size, 200))
    seen = set()
    written = 0
    token = None
    page_no = 0

    with open(output, "w", newline="", encoding="utf-8-sig") as fh:
        writer = csv.DictWriter(fh, fieldnames=CSV_FIELDS)
        writer.writeheader()

        while True:
            page_no += 1
            want = page_size
            if args.max_reviews:
                want = min(page_size, args.max_reviews - written)
                if want <= 0:
                    break

            items, token = reviews(
                args.app_id,
                lang=args.lang,
                country=args.country,
                sort=getattr(Sort, args.sort),
                count=want,
                filter_score_with=args.filter_score_with,
                continuation_token=token,
            )

            new_rows = 0
            for item in items:
                review_id = item.get("reviewId")
                if review_id and review_id in seen:
                    continue
                if review_id:
                    seen.add(review_id)
                writer.writerow(flatten(item))
                written += 1
                new_rows += 1
                if args.max_reviews and written >= args.max_reviews:
                    break

            print(
                f"[page {page_no}] 本页 {len(items)} 条，去重后新增 {new_rows} 条，"
                f"累计 {written} 条 -> {output}",
                file=sys.stderr,
            )
            fh.flush()

            if not items or token is None or new_rows == 0:
                break
            if args.max_reviews and written >= args.max_reviews:
                break
            if args.sleep_ms > 0:
                time.sleep(args.sleep_ms / 1000.0)

    print(f"完成：共 {written} 条评论已写入 {output}", file=sys.stderr)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
