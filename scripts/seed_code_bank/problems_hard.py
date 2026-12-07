"""Đề code mức KHÓ (quy hoạch động, đồ thị, tìm kiếm nhị phân). Cùng định dạng với problems_basic.py.

Test lớn được sinh ngẫu nhiên có seed cố định nhưng giữ dưới 16000 ký tự mỗi ô (giới hạn của cuộc thi).
"""
import random

R = random.Random(20261208)


def _nums(n, lo, hi):
    return " ".join(str(R.randint(lo, hi)) for _ in range(n))


def _graph(n, m, wmax):
    edges = ["%d %d %d" % (R.randint(1, n), R.randint(1, n), R.randint(1, wmax)) for _ in range(m)]
    return "%d %d\n%s" % (n, m, "\n".join(edges))


def _dag(n, m):
    """Đồ thị có hướng không chu trình: mọi cạnh đi từ đỉnh nhỏ sang đỉnh lớn hơn."""
    edges = []
    for _ in range(m):
        u = R.randint(1, n - 1)
        edges.append("%d %d" % (u, R.randint(u + 1, n)))
    return "%d %d\n%s" % (n, m, "\n".join(edges))


def _maze(h, w):
    g = [["#" if R.random() < 0.28 else "." for _ in range(w)] for _ in range(h)]
    g[0][0], g[h - 1][w - 1] = "S", "E"
    return "%d %d\n%s" % (h, w, "\n".join("".join(r) for r in g))


PROBLEMS = [
    dict(
        slug="day-con-tang-dai-nhat", title="Dãy con tăng dài nhất", difficulty="HARD", points=300,
        statement="Cho dãy n số nguyên. Tìm độ dài dãy con (không cần liên tiếp) TĂNG NGẶT dài nhất.",
        input_format="Dòng 1: n (1 ≤ n ≤ 2·10^5). Dòng 2: n số nguyên |a_i| ≤ 10^9.",
        output_format="Độ dài dãy con tăng dài nhất.",
        solution="import bisect\ninput()\nt = []\nfor x in map(int, input().split()):\n    i = bisect.bisect_left(t, x)\n"
                 "    if i == len(t):\n        t.append(x)\n    else:\n        t[i] = x\nprint(len(t))\n",
        tests=["8\n10 9 2 5 3 7 101 18", "5\n5 4 3 2 1", "6\n1 1 1 1 1 1", "1\n42",
               "1200\n" + _nums(1200, -10**9, 10**9), "1500\n" + " ".join(str(i // 3) for i in range(1500))],
    ),
    dict(
        slug="cai-tui", title="Balo mua khoá học (cái túi 0/1)", difficulty="HARD", points=300,
        statement="Có n khoá học, khoá thứ i giá w_i nghìn đồng và mang lại v_i điểm kỹ năng. Với ngân sách W, chọn mỗi "
                  "khoá tối đa một lần sao cho tổng giá ≤ W và tổng điểm lớn nhất.",
        input_format="Dòng 1: n W (1 ≤ n ≤ 100, 1 ≤ W ≤ 10^4). n dòng sau: w_i v_i (1 ≤ w_i ≤ 10^4, 0 ≤ v_i ≤ 10^6).",
        output_format="Tổng điểm lớn nhất.",
        solution="n, W = map(int, input().split())\ndp = [0] * (W + 1)\nfor _ in range(n):\n    w, v = map(int, input().split())\n"
                 "    for c in range(W, w - 1, -1):\n        if dp[c - w] + v > dp[c]:\n            dp[c] = dp[c - w] + v\n"
                 "print(max(dp))\n",
        tests=["4 7\n1 1\n3 4\n4 5\n5 7", "1 5\n10 100", "3 50\n10 60\n20 100\n30 120", "2 3\n3 5\n3 6",
               "100 5000\n" + "\n".join("%d %d" % (R.randint(1, 900), R.randint(0, 10**6)) for _ in range(100))],
    ),
    dict(
        slug="duong-di-ngan-nhat", title="Đường đi ngắn nhất (Dijkstra)", difficulty="HARD", points=300,
        statement="Đồ thị có hướng n đỉnh, m cạnh có trọng số dương. In độ dài đường đi ngắn nhất từ đỉnh 1 tới mọi đỉnh "
                  "2..n; đỉnh không tới được in `-1`.",
        input_format="Dòng 1: n m (2 ≤ n ≤ 10^4, 1 ≤ m ≤ 5·10^4). m dòng sau: u v w (1 ≤ w ≤ 10^6).",
        output_format="Một dòng gồm n-1 số.",
        solution="import sys, heapq\nd = sys.stdin.buffer.read().split()\nn, m = int(d[0]), int(d[1])\n"
                 "g = [[] for _ in range(n + 1)]\nfor i in range(m):\n    u, v, w = int(d[2 + 3 * i]), int(d[3 + 3 * i]), int(d[4 + 3 * i])\n"
                 "    g[u].append((v, w))\nINF = float('inf')\ndist = [INF] * (n + 1)\ndist[1] = 0\nq = [(0, 1)]\nwhile q:\n"
                 "    du, u = heapq.heappop(q)\n    if du > dist[u]:\n        continue\n    for v, w in g[u]:\n"
                 "        if du + w < dist[v]:\n            dist[v] = du + w\n            heapq.heappush(q, (dist[v], v))\n"
                 "print(' '.join(str(x) if x < INF else '-1' for x in dist[2:]))\n",
        tests=["4 5\n1 2 4\n1 3 1\n3 2 2\n2 4 5\n3 4 8", "3 1\n2 3 5", "2 2\n1 2 7\n1 2 3",
               _graph(300, 1200, 1000), _graph(500, 900, 10**6)],
    ),
    dict(
        slug="thanh-phan-lien-thong", title="Nhóm bạn (thành phần liên thông)", difficulty="HARD", points=300,
        statement="Có n học viên và m cặp bạn bè (quan hệ hai chiều, bắc cầu). In số nhóm bạn và kích thước nhóm lớn nhất.",
        input_format="Dòng 1: n m (1 ≤ n ≤ 10^5, 0 ≤ m ≤ 10^5). m dòng sau: u v.",
        output_format="Hai số: số nhóm và kích thước nhóm lớn nhất.",
        solution="import sys\nd = sys.stdin.buffer.read().split()\nn, m = int(d[0]), int(d[1])\np = list(range(n + 1))\n"
                 "def f(x):\n    while p[x] != x:\n        p[x] = p[p[x]]\n        x = p[x]\n    return x\n"
                 "for i in range(m):\n    a, b = f(int(d[2 + 2 * i])), f(int(d[3 + 2 * i]))\n    if a != b:\n        p[a] = b\n"
                 "from collections import Counter\nc = Counter(f(i) for i in range(1, n + 1))\nprint(len(c), max(c.values()))\n",
        tests=["5 3\n1 2\n2 3\n4 5", "4 0", "3 3\n1 2\n2 3\n3 1", "1 0",
               "2000 1500\n" + "\n".join("%d %d" % (R.randint(1, 2000), R.randint(1, 2000)) for _ in range(1500))],
    ),
    dict(
        slug="leo-cau-thang", title="Leo cầu thang (số rất lớn)", difficulty="HARD", points=300,
        statement="Mỗi bước được leo 1 hoặc 2 bậc. Đếm số cách leo hết n bậc, lấy dư cho 10^9+7. Chú ý n rất lớn nên "
                  "cần lũy thừa ma trận hoặc nhân đôi.",
        input_format="Một số nguyên n (1 ≤ n ≤ 10^18).",
        output_format="Số cách mod 1000000007.",
        solution="M = 10 ** 9 + 7\ndef fib(n):\n    if n == 0:\n        return (0, 1)\n    a, b = fib(n >> 1)\n"
                 "    c = a * (2 * b - a) % M\n    d = (a * a + b * b) % M\n    return (d, (c + d) % M) if n & 1 else (c, d)\n"
                 "print(fib(int(input()) + 1)[0])\n",
        tests=["3", "1", "2", "10", "1000000", "1000000000000000000"],
    ),
    dict(
        slug="khoang-cach-sua", title="Khoảng cách sửa chuỗi", difficulty="HARD", points=300,
        statement="Đếm số thao tác ít nhất (chèn, xoá hoặc thay một ký tự) để biến chuỗi A thành chuỗi B.",
        input_format="Dòng 1: chuỗi A. Dòng 2: chuỗi B. Độ dài mỗi chuỗi từ 0 đến 2000, chỉ gồm chữ thường.",
        output_format="Số thao tác ít nhất.",
        solution="a = input().strip()\nb = input().strip()\nprev = list(range(len(b) + 1))\nfor i, x in enumerate(a, 1):\n"
                 "    cur = [i] + [0] * len(b)\n    for j, y in enumerate(b, 1):\n"
                 "        cur[j] = min(prev[j] + 1, cur[j - 1] + 1, prev[j - 1] + (x != y))\n    prev = cur\nprint(prev[-1])\n",
        tests=["horse\nros", "intention\nexecution", "\nabc", "same\nsame",
               "".join(R.choice("abc") for _ in range(1000)) + "\n" + "".join(R.choice("abc") for _ in range(900))],
    ),
    dict(
        slug="chia-go", title="Cắt gỗ (tìm kiếm nhị phân đáp án)", difficulty="HARD", points=300,
        statement="Có n thanh gỗ độ dài a_i. Cần cắt ra ít nhất k đoạn có cùng độ dài nguyên L (phần thừa bỏ đi). Tìm L "
                  "lớn nhất; nếu không cắt được đoạn nào độ dài ≥ 1 thì in 0.",
        input_format="Dòng 1: n k (1 ≤ n ≤ 10^5, 1 ≤ k ≤ 10^9). Dòng 2: n số a_i (1 ≤ a_i ≤ 10^9).",
        output_format="L lớn nhất.",
        solution="n, k = map(int, input().split())\na = list(map(int, input().split()))\nlo, hi = 0, max(a)\nwhile lo < hi:\n"
                 "    mid = (lo + hi + 1) // 2\n    if sum(x // mid for x in a) >= k:\n        lo = mid\n    else:\n"
                 "        hi = mid - 1\nprint(lo)\n",
        tests=["4 11\n802 743 457 539", "1 1\n5", "2 100\n3 4", "3 3\n10 10 10",
               "1000 777777\n" + _nums(1000, 1, 10**9)],
    ),
    dict(
        slug="me-cung-bfs", title="Thoát mê cung (BFS)", difficulty="HARD", points=300,
        statement="Mê cung h × w gồm `.` (đi được), `#` (tường), `S` (xuất phát), `E` (đích). Mỗi bước đi sang ô kề cạnh. "
                  "In số bước ít nhất từ S tới E, không tới được thì in `-1`.",
        input_format="Dòng 1: h w (1 ≤ h, w ≤ 100). h dòng sau mô tả mê cung, có đúng một S và một E.",
        output_format="Số bước ít nhất hoặc -1.",
        solution="from collections import deque\nh, w = map(int, input().split())\ng = [input() for _ in range(h)]\n"
                 "s = next((i, j) for i in range(h) for j in range(w) if g[i][j] == 'S')\nd = {s: 0}\nq = deque([s])\nans = -1\n"
                 "while q:\n    i, j = q.popleft()\n    if g[i][j] == 'E':\n        ans = d[(i, j)]\n        break\n"
                 "    for x, y in ((i + 1, j), (i - 1, j), (i, j + 1), (i, j - 1)):\n"
                 "        if 0 <= x < h and 0 <= y < w and g[x][y] != '#' and (x, y) not in d:\n"
                 "            d[(x, y)] = d[(i, j)] + 1\n            q.append((x, y))\nprint(ans)\n",
        tests=["3 4\nS..#\n.#..\n...E", "2 2\nS#\n#E", "1 2\nSE", _maze(40, 60), _maze(100, 100)],
    ),
    dict(
        slug="thu-tu-mon-hoc", title="Thứ tự học các môn (sắp xếp tô-pô)", difficulty="HARD", points=300,
        statement="Có n môn học và m điều kiện `u v` nghĩa là phải học môn u trước môn v. In một thứ tự học hợp lệ; nếu có "
                  "nhiều thứ tự, in thứ tự nhỏ nhất theo từ điển. Nếu có vòng lặp điều kiện thì in `IMPOSSIBLE`.",
        input_format="Dòng 1: n m (1 ≤ n ≤ 10^5, 0 ≤ m ≤ 2·10^5). m dòng sau: u v (u ≠ v).",
        output_format="n số trên một dòng, hoặc IMPOSSIBLE.",
        solution="import sys, heapq\nd = sys.stdin.buffer.read().split()\nn, m = int(d[0]), int(d[1])\n"
                 "g = [[] for _ in range(n + 1)]\nind = [0] * (n + 1)\nfor i in range(m):\n"
                 "    u, v = int(d[2 + 2 * i]), int(d[3 + 2 * i])\n    g[u].append(v)\n    ind[v] += 1\n"
                 "q = [i for i in range(1, n + 1) if ind[i] == 0]\nheapq.heapify(q)\nres = []\nwhile q:\n"
                 "    u = heapq.heappop(q)\n    res.append(u)\n    for v in g[u]:\n        ind[v] -= 1\n        if ind[v] == 0:\n"
                 "            heapq.heappush(q, v)\nprint(' '.join(map(str, res)) if len(res) == n else 'IMPOSSIBLE')\n",
        tests=["4 3\n1 2\n1 3\n3 4", "3 3\n1 2\n2 3\n3 1", "3 0", "5 4\n5 1\n4 1\n3 2\n2 1",
               _dag(800, 1000)],
    ),
]
