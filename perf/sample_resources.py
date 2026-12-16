"""Ghi CPU/RAM của backend, PostgreSQL, k6 và các container Docker mỗi vài giây trong lúc đo tải.

    python perf/sample_resources.py <tệp.csv> [chu_kỳ_giây]

Dừng bằng cách tạo tệp <tệp.csv>.stop (script chạy đo sẽ làm việc này).
CPU tính theo % của MỘT lõi logic (100 = một lõi chạy đầy), cộng dồn mọi tiến trình cùng nhóm.
"""
import csv
import os
import subprocess
import sys
import time

import psutil

GROUPS = {"backend": ("api-perf.exe",), "postgres": ("postgres.exe",), "k6": ("k6.exe",)}
CONTAINERS = ("backend-judge_server-1", "backend-judge_worker-1", "study_redis")


def docker_stats():
    try:
        out = subprocess.run(
            ["docker", "stats", "--no-stream", "--format", "{{.Name}};{{.CPUPerc}};{{.MemUsage}}", *CONTAINERS],
            capture_output=True, text=True, timeout=10).stdout
    except Exception:
        return {}
    res = {}
    for line in out.splitlines():
        name, cpu, mem = line.split(";")
        used = mem.split("/")[0].strip()
        mib = float(used[:-3]) * (1024 if used.endswith("GiB") else 1) if used[-3:] in ("MiB", "GiB") else 0.0
        res[name] = (float(cpu.rstrip("%") or 0), mib)
    return res


def main():
    path, period = sys.argv[1], float(sys.argv[2]) if len(sys.argv) > 2 else 5
    procs = {}
    with open(path, "w", newline="", encoding="utf-8") as f:
        w = csv.writer(f)
        cols = ["t"] + [f"{g}_{m}" for g in GROUPS for m in ("cpu", "rss_mb")]
        cols += [f"{c}_{m}" for c in CONTAINERS for m in ("cpu", "mem_mb")] + ["sys_cpu", "sys_mem_used_mb"]
        w.writerow(cols)
        psutil.cpu_percent(None)
        while not os.path.exists(path + ".stop"):
            for p in psutil.process_iter(["name"]):
                try:
                    if p.pid not in procs and any(p.info["name"] in names for names in GROUPS.values()):
                        p.cpu_percent(None)
                        procs[p.pid] = p
                except (psutil.Error, OSError):
                    pass
            time.sleep(period)
            row = [round(time.time(), 1)]
            for names in GROUPS.values():
                cpu = rss = 0.0
                for pid, p in list(procs.items()):
                    try:
                        if p.name() in names:
                            cpu += p.cpu_percent(None)
                            rss += p.memory_info().rss / 2**20
                    except (psutil.Error, OSError):
                        procs.pop(pid, None)
                row += [round(cpu, 1), round(rss, 1)]
            ds = docker_stats()
            for c in CONTAINERS:
                row += list(ds.get(c, (None, None)))
            vm = psutil.virtual_memory()
            row += [psutil.cpu_percent(None), round(vm.used / 2**20)]
            w.writerow(row)
            f.flush()


if __name__ == "__main__":
    main()
