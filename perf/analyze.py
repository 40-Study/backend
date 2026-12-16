"""Gom kết quả k6 (--summary-export) và bộ ghi tài nguyên thành bảng Markdown + biểu đồ.

    python perf/analyze.py perf/results/2026-12-16 [thư_mục_ảnh]

Mỗi (kịch bản, số VU) có thể có nhiều lượt chạy; bảng lấy trung bình các lượt và in cả độ lệch giữa
hai lượt của p95 để thấy kết quả có ổn định không.
"""
import csv
import glob
import json
import os
import re
import statistics as st
import sys
from collections import defaultdict

NAMES = {
    "k1-catalog": "K1 Duyệt danh mục khóa học",
    "k2-progress": "K2 Ghi tiến độ video",
    "k3-judge": "K3 Nộp bài code 20 test",
    "k4-live-join": "K4 Vào phòng học trực tuyến",
}


def load(folder):
    runs = defaultdict(list)
    for path in sorted(glob.glob(os.path.join(folder, "*.json"))):
        m = re.match(r"(k\d-[a-z-]+)_vu(\d+)_run(\d+)\.json$", os.path.basename(path))
        if not m:
            continue
        d = json.load(open(path, encoding="utf-8"))["metrics"]
        dur = d["http_req_duration{scenario:main}"]
        reqs = d["http_reqs{scenario:main}"]
        failed = d["http_req_failed{scenario:main}"]
        row = {
            "run": int(m.group(3)), "avg": dur["avg"], "med": dur["med"], "p95": dur["p(95)"], "p99": dur["p(99)"],
            "max": dur["max"], "rps": reqs["rate"], "count": reqs["count"],
            "fail": failed.get("value", failed.get("rate", 0)) * 100,
        }
        if "judge_accepted" in d:
            row["accepted"] = d["judge_accepted"].get("value", d["judge_accepted"].get("rate", 0)) * 100
        res_path = path[:-5] + ".res.csv"
        if os.path.exists(res_path):
            rows = list(csv.DictReader(open(res_path, encoding="utf-8")))
            busy = [r for r in rows if float(r["k6_cpu"] or 0) > 0] or rows

            def peak(col):
                vals = [float(r[col]) for r in busy if r.get(col) not in ("", None)]
                return max(vals) if vals else None

            def mean(col):
                vals = [float(r[col]) for r in busy if r.get(col) not in ("", None)]
                return st.mean(vals) if vals else None

            row.update({
                "be_cpu": mean("backend_cpu"), "be_rss": peak("backend_rss_mb"),
                "pg_cpu": mean("postgres_cpu"), "k6_cpu": mean("k6_cpu"), "sys_cpu": mean("sys_cpu"),
                "judge_cpu": mean("backend-judge_worker-1_cpu"),
            })
        runs[(m.group(1), int(m.group(2)))].append(row)
    return runs


def agg(rows, key):
    vals = [r[key] for r in rows if r.get(key) is not None]
    return st.mean(vals) if vals else None


def fmt_ms(v):
    if v is None:
        return "–"
    return f"{v / 1000:.2f} s".replace(".", ",") if v >= 1000 else f"{v:.0f} ms"


def fmt(v, nd=1):
    return "–" if v is None else f"{v:.{nd}f}".replace(".", ",")


def table(runs):
    out = ["| Kịch bản | VU | Yêu cầu/s | Trung vị | p95 | p99 | Lỗi (%) | CPU backend (%) | CPU PostgreSQL (%) | p95 từng lượt |",
           "|---|---|---|---|---|---|---|---|---|---|"]
    for (s, v) in sorted(runs, key=lambda k: (k[0], k[1])):
        rows = runs[(s, v)]
        per = " / ".join(fmt_ms(r["p95"]) for r in sorted(rows, key=lambda r: r["run"]))
        out.append(f"| {s} | {v} | {fmt(agg(rows, 'rps'))} | {fmt_ms(agg(rows, 'med'))} | {fmt_ms(agg(rows, 'p95'))} | "
                   f"{fmt_ms(agg(rows, 'p99'))} | {fmt(agg(rows, 'fail'), 2)} | {fmt(agg(rows, 'be_cpu'), 0)} | "
                   f"{fmt(agg(rows, 'pg_cpu'), 0)} | {per} |")
        if s == "k3-judge":
            out[-1] += f" chấp nhận {fmt(agg(rows, 'accepted'))}%, CPU judge {fmt(agg(rows, 'judge_cpu'), 0)}%"
    return "\n".join(out)


def charts(runs, img_dir):
    import matplotlib
    matplotlib.use("Agg")
    import matplotlib.pyplot as plt
    plt.rcParams.update({"font.family": "Times New Roman", "font.size": 12})
    os.makedirs(img_dir, exist_ok=True)

    fig, ax = plt.subplots(figsize=(6.3, 3.6), dpi=200)
    for s, marker in (("k1-catalog", "o"), ("k2-progress", "s"), ("k4-live-join", "^")):
        pts = sorted((v, agg(runs[(s2, v)], "p95")) for (s2, v) in runs if s2 == s)
        if pts:
            ax.plot([p[0] for p in pts], [p[1] for p in pts], marker=marker, label=NAMES[s])
    ax.axhline(300, color="gray", linestyle="--", linewidth=1)
    ax.text(200, 330, "mục tiêu p95 = 300 ms ", color="gray", va="bottom", ha="right", fontsize=10)
    ax.set_xticks([10, 50, 100, 200])
    ax.set_xlabel("Số người dùng ảo đồng thời (VU)")
    ax.set_ylabel("p95 thời gian phản hồi (ms)")
    ax.grid(alpha=0.3)
    ax.legend(fontsize=10)
    fig.tight_layout()
    fig.savefig(os.path.join(img_dir, "c6-hieu-nang-p95-api.png"))
    plt.close(fig)

    pts = sorted((v, runs[(s, v)]) for (s, v) in runs if s == "k3-judge")
    if pts:
        fig, ax = plt.subplots(figsize=(6.3, 3.4), dpi=200)
        xs = [p[0] for p in pts]
        ax.plot(xs, [agg(r, "med") / 1000 for _, r in pts], marker="o", label="Trung vị")
        ax.plot(xs, [agg(r, "p95") / 1000 for _, r in pts], marker="s", label="p95")
        ax.axhline(10, color="gray", linestyle="--", linewidth=1)
        ax.text(xs[-1], 11.5, "mục tiêu 10 s ", color="gray", va="bottom", ha="right", fontsize=10)
        ax.set_xlabel("Số học viên nộp bài đồng thời (VU)")
        ax.set_ylabel("Thời gian chấm một bài (s)")
        ax.set_xticks(xs)
        ax.grid(alpha=0.3)
        ax.legend(fontsize=10)
        fig.tight_layout()
        fig.savefig(os.path.join(img_dir, "c6-hieu-nang-cham-code.png"))
        plt.close(fig)


if __name__ == "__main__":
    sys.stdout.reconfigure(encoding="utf-8")
    folder = sys.argv[1]
    runs = load(folder)
    print(table(runs))
    if len(sys.argv) > 2:
        charts(runs, sys.argv[2])
