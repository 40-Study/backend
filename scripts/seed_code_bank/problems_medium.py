"""Đề code mức TRUNG BÌNH (chuỗi, mảng, hai con trỏ, ngăn xếp). Cùng định dạng với problems_basic.py."""
import random

R = random.Random(20261207)


def _nums(n, lo, hi):
    return " ".join(str(R.randint(lo, hi)) for _ in range(n))


def _brackets(n):
    s, st = [], []
    for _ in range(n):
        if st and R.random() < 0.5:
            s.append({"(": ")", "[": "]", "{": "}"}[st.pop()])
        else:
            c = R.choice("([{")
            st.append(c)
            s.append(c)
    while st:
        s.append({"(": ")", "[": "]", "{": "}"}[st.pop()])
    return "".join(s)


PROBLEMS = [
    dict(
        slug="chuoi-doi-xung", title="Chuỗi đối xứng", difficulty="MEDIUM", points=200,
        statement="Một câu là đối xứng nếu sau khi bỏ mọi ký tự không phải chữ cái/chữ số và đổi về chữ thường, nó đọc "
                  "xuôi ngược như nhau. In `YES` hoặc `NO`.",
        input_format="Một dòng văn bản ASCII dài tối đa 10^5 ký tự.",
        output_format="YES hoặc NO.",
        solution="s = [c for c in input().lower() if c.isalnum()]\nprint('YES' if s == s[::-1] else 'NO')\n",
        tests=["A man, a plan, a canal: Panama", "race a car", "!!!", "No 'x' in Nixon", "ab", "0P"],
    ),
    dict(
        slug="ngoac-hop-le", title="Dãy ngoặc hợp lệ", difficulty="MEDIUM", points=200,
        statement="Cho chuỗi chỉ gồm `()[]{}`. Chuỗi hợp lệ nếu mọi ngoặc mở được đóng đúng loại và đúng thứ tự. "
                  "In `YES` hoặc `NO`.",
        input_format="Một dòng, độ dài 1 đến 10^4.",
        output_format="YES hoặc NO.",
        solution="s = input().strip()\nst = []\npair = {')': '(', ']': '[', '}': '{'}\nok = True\nfor c in s:\n"
                 "    if c in '([{':\n        st.append(c)\n    elif not st or st.pop() != pair[c]:\n        ok = False\n"
                 "        break\nprint('YES' if ok and not st else 'NO')\n",
        tests=["([]{})", "([)]", "(", "]", _brackets(3000), _brackets(3000)[:-1], "{[()()]}[]"],
    ),
    dict(
        slug="tan-suat-tu", title="Top k từ xuất hiện nhiều nhất", difficulty="MEDIUM", points=200,
        statement="Cho một đoạn văn bản chữ thường gồm các từ cách nhau bởi khoảng trắng. In k từ xuất hiện nhiều nhất, "
                  "mỗi dòng `tu so_lan`. Cùng số lần thì từ nhỏ hơn theo thứ tự từ điển đứng trước.",
        input_format="Dòng 1: k (1 ≤ k ≤ số từ khác nhau). Dòng 2: văn bản, tối đa 10^4 từ.",
        output_format="k dòng.",
        solution="from collections import Counter\nk = int(input())\nc = Counter(input().split())\n"
                 "for w, n in sorted(c.items(), key=lambda x: (-x[1], x[0]))[:k]:\n    print(w, n)\n",
        tests=["2\nhoc hoc lap trinh hoc lap", "1\nmot", "3\nb a c b a c", "2\nz y x w",
               "5\n" + " ".join(R.choice(["react", "vue", "go", "rust", "java", "python", "dart", "swift"])
                                for _ in range(1500))],
    ),
    dict(
        slug="so-lon-thu-hai", title="Số lớn thứ hai (khác nhau)", difficulty="MEDIUM", points=200,
        statement="Cho dãy n số nguyên. In giá trị lớn thứ hai trong các giá trị PHÂN BIỆT. Nếu không có thì in `NONE`.",
        input_format="Dòng 1: n (1 ≤ n ≤ 10^5). Dòng 2: n số nguyên |a_i| ≤ 10^9.",
        output_format="Giá trị lớn thứ hai hoặc NONE.",
        solution="input()\na = sorted(set(map(int, input().split())))\nprint(a[-2] if len(a) > 1 else 'NONE')\n",
        tests=["5\n4 1 4 3 2", "3\n7 7 7", "1\n5", "2\n-1 -2", "1300\n" + _nums(1300, -10**9, 10**9)],
    ),
    dict(
        slug="tong-day-con-lon-nhat", title="Dãy con liên tiếp có tổng lớn nhất", difficulty="MEDIUM", points=200,
        statement="Cho dãy n số nguyên. Tìm tổng lớn nhất của một dãy con liên tiếp KHÔNG rỗng.",
        input_format="Dòng 1: n (1 ≤ n ≤ 2·10^5). Dòng 2: n số nguyên |a_i| ≤ 10^9.",
        output_format="Tổng lớn nhất.",
        solution="input()\nbest = cur = None\nfor x in map(int, input().split()):\n"
                 "    cur = x if cur is None or cur < 0 else cur + x\n    best = cur if best is None or cur > best else best\n"
                 "print(best)\n",
        tests=["9\n-2 1 -3 4 -1 2 1 -5 4", "3\n-3 -1 -2", "1\n100", "5\n1 2 3 4 5",
               "1200\n" + _nums(1200, -10**9, 10**9), "1500\n" + _nums(1500, -100, 90)],
    ),
    dict(
        slug="hai-so-co-tong", title="Hai số có tổng bằng X", difficulty="MEDIUM", points=200,
        statement="Cho dãy n số nguyên và số X. Tìm hai chỉ số i < j (đánh số từ 1) sao cho a_i + a_j = X. Nếu có nhiều "
                  "cặp, chọn cặp có j nhỏ nhất, rồi i nhỏ nhất. Không có thì in `-1`.",
        input_format="Dòng 1: n và X (2 ≤ n ≤ 10^5, |X| ≤ 2·10^9). Dòng 2: n số nguyên |a_i| ≤ 10^9.",
        output_format="Hai chỉ số i j, hoặc -1.",
        solution="n, x = map(int, input().split())\na = list(map(int, input().split()))\nfirst = {}\nans = '-1'\n"
                 "for j, v in enumerate(a, 1):\n    if x - v in first:\n        ans = '%d %d' % (first[x - v], j)\n        break\n"
                 "    first.setdefault(v, j)\nprint(ans)\n",
        tests=["4 9\n2 7 11 15", "3 10\n1 2 3", "4 6\n3 3 3 3", "5 0\n-5 1 2 5 -1",
               "1500 77\n" + _nums(1500, -10**6, 10**6)],
    ),
    dict(
        slug="sang-nguyen-to", title="Đếm số nguyên tố không vượt quá N", difficulty="MEDIUM", points=200,
        statement="Đếm số các số nguyên tố p với 2 ≤ p ≤ N.",
        input_format="Một số nguyên N (1 ≤ N ≤ 5·10^6).",
        output_format="Số lượng số nguyên tố.",
        solution="n = int(input())\nif n < 2:\n    print(0)\nelse:\n    s = bytearray([1]) * (n + 1)\n    s[0] = s[1] = 0\n"
                 "    i = 2\n    while i * i <= n:\n        if s[i]:\n            s[i * i::i] = bytearray(len(range(i * i, n + 1, i)))\n"
                 "        i += 1\n    print(sum(s))\n",
        tests=["10", "1", "2", "100", "1000000", "5000000"],
    ),
    dict(
        slug="chuan-hoa-ho-ten", title="Chuẩn hoá họ tên", difficulty="MEDIUM", points=200,
        statement="Chuẩn hoá họ tên (không dấu): bỏ khoảng trắng thừa, mỗi từ viết hoa chữ cái đầu, các chữ còn lại viết "
                  "thường. Sau đó in thêm dòng thứ hai là email dạng `ten.ho.cac_chu_dau_ten_dem@40study.vn` viết thường "
                  "(ví dụ `nguyen van an` → `an.nguyen.v@40study.vn`; chỉ có 2 từ thì bỏ phần tên đệm và dấu chấm cuối).",
        input_format="Một dòng có 2 đến 6 từ chữ cái Latin, có thể có khoảng trắng thừa.",
        output_format="Dòng 1: họ tên chuẩn. Dòng 2: email.",
        solution="w = [x.capitalize() for x in input().split()]\nprint(' '.join(w))\n"
                 "mid = ''.join(x[0] for x in w[1:-1]).lower()\n"
                 "print('%s.%s%s@40study.vn' % (w[-1].lower(), w[0].lower(), '.' + mid if mid else ''))\n",
        tests=["  nguyen   van an ", "TRAN thi BICH ngoc", "le minh", "pHaM   gIa   hUy", "do thi thu ha anh thu"],
    ),
    dict(
        slug="xoay-ma-tran", title="Xoay ma trận 90 độ", difficulty="MEDIUM", points=200,
        statement="Cho ma trận n hàng m cột. In ma trận sau khi xoay 90 độ theo chiều kim đồng hồ.",
        input_format="Dòng 1: n m (1 ≤ n, m ≤ 50). n dòng sau, mỗi dòng m số nguyên.",
        output_format="m dòng, mỗi dòng n số, cách nhau một dấu cách.",
        solution="n, m = map(int, input().split())\na = [input().split() for _ in range(n)]\n"
                 "for col in zip(*a[::-1]):\n    print(' '.join(col))\n",
        tests=["2 3\n1 2 3\n4 5 6", "1 1\n9", "3 1\n1\n2\n3",
               "20 15\n" + "\n".join(_nums(15, 0, 99) for _ in range(20))],
    ),
    dict(
        slug="gop-khoang", title="Gộp lịch học trùng giờ", difficulty="MEDIUM", points=200,
        statement="Cho n khoảng thời gian [l, r] (phút trong ngày). Gộp các khoảng giao nhau hoặc chạm nhau (r của khoảng "
                  "này = l của khoảng kia) rồi in các khoảng kết quả theo thứ tự tăng dần.",
        input_format="Dòng 1: n (1 ≤ n ≤ 10^5). n dòng sau: l r (0 ≤ l ≤ r ≤ 1440).",
        output_format="Mỗi dòng một khoảng `l r`.",
        solution="import sys\nd = sys.stdin.read().split()\nn = int(d[0])\n"
                 "a = sorted((int(d[1 + 2 * i]), int(d[2 + 2 * i])) for i in range(n))\nres = []\nfor l, r in a:\n"
                 "    if res and l <= res[-1][1]:\n        res[-1][1] = max(res[-1][1], r)\n    else:\n        res.append([l, r])\n"
                 "print('\\n'.join('%d %d' % (l, r) for l, r in res))\n",
        tests=["3\n60 120\n90 150\n200 210", "2\n0 10\n10 20", "1\n5 5", "3\n100 200\n0 50\n150 160",
               "300\n" + "\n".join("%d %d" % (l, l + R.randint(0, 40)) for l in (R.randint(0, 1400) for _ in range(300)))],
    ),
]
