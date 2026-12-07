"""Đề code mức DỄ cho ngân hàng đề seed (đọc stdin, in stdout).

Mỗi đề: slug, title, difficulty, points, statement, input_format, output_format, solution (mã Python 3.8 chạy được
trên Judge0), tests (danh sách input; 2 test đầu công khai, còn lại ẩn). Đầu ra mong đợi KHÔNG viết tay: gen_code_bank.py
chạy `solution` trên từng input để sinh ra, nên test luôn khớp lời giải mẫu.
"""
import random

R = random.Random(20261206)


def _nums(n, lo, hi):
    return " ".join(str(R.randint(lo, hi)) for _ in range(n))


PROBLEMS = [
    dict(
        slug="chan-le", title="Chẵn hay lẻ", difficulty="EASY", points=100,
        statement="Cho một số nguyên n. In `CHAN` nếu n chẵn, ngược lại in `LE`.",
        input_format="Một dòng chứa số nguyên n (-10^18 ≤ n ≤ 10^18).",
        output_format="Một dòng: CHAN hoặc LE.",
        solution="n = int(input())\nprint('CHAN' if n % 2 == 0 else 'LE')\n",
        tests=["4", "7", "0", "-3", "-1000000000000000000", "999999999999999999"],
    ),
    dict(
        slug="max-cua-day", title="Số lớn nhất và vị trí", difficulty="EASY", points=100,
        statement="Cho dãy n số nguyên. In ra giá trị lớn nhất và vị trí (đánh số từ 1) xuất hiện ĐẦU TIÊN của nó.",
        input_format="Dòng 1: n (1 ≤ n ≤ 10^5). Dòng 2: n số nguyên |a_i| ≤ 10^9.",
        output_format="Một dòng: giá trị lớn nhất và vị trí, cách nhau một dấu cách.",
        solution="n = int(input())\na = list(map(int, input().split()))\nm = max(a)\nprint(m, a.index(m) + 1)\n",
        tests=["5\n3 9 2 9 1", "1\n-7", "4\n-5 -2 -9 -2", "6\n0 0 0 0 0 0",
               "300\n" + _nums(300, -10**9, 10**9), "1000\n" + _nums(1000, -50, 50)],
    ),
    dict(
        slug="dem-nguyen-am", title="Đếm nguyên âm", difficulty="EASY", points=100,
        statement="Cho một dòng văn bản tiếng Anh. Đếm số nguyên âm (a, e, i, o, u), không phân biệt hoa thường.",
        input_format="Một dòng văn bản dài tối đa 1000 ký tự (có thể có dấu cách và dấu câu).",
        output_format="Một số nguyên: số nguyên âm.",
        solution="s = input()\nprint(sum(1 for c in s.lower() if c in 'aeiou'))\n",
        tests=["Hello World", "rhythm", "AEIOU aeiou", "Programming is FUN!", "x", "The quick brown fox jumps over the lazy dog"],
    ),
    dict(
        slug="dao-chuoi", title="Đảo ngược từng từ", difficulty="EASY", points=100,
        statement="Cho một câu gồm các từ cách nhau đúng một dấu cách. Đảo ngược THỨ TỰ các từ (không đảo chữ trong từ).",
        input_format="Một dòng gồm 1 đến 100 từ, mỗi từ chỉ gồm chữ cái Latin và chữ số.",
        output_format="Câu sau khi đảo thứ tự từ.",
        solution="print(' '.join(input().split()[::-1]))\n",
        tests=["hoc lap trinh vui", "xin chao", "mot", "a b c d e f g", "React Next Vue Angular Svelte",
               " ".join("tu%d" % i for i in range(1, 101))],
    ),
    dict(
        slug="fizzbuzz", title="FizzBuzz", difficulty="EASY", points=100,
        statement="In các số từ 1 đến n, mỗi số một dòng. Số chia hết cho 3 thay bằng `Fizz`, chia hết cho 5 thay bằng "
                  "`Buzz`, chia hết cho cả 3 và 5 thay bằng `FizzBuzz`.",
        input_format="Một số nguyên n (1 ≤ n ≤ 1000).",
        output_format="n dòng theo quy tắc trên.",
        solution="n = int(input())\nfor i in range(1, n + 1):\n"
                 "    print('FizzBuzz' if i % 15 == 0 else 'Fizz' if i % 3 == 0 else 'Buzz' if i % 5 == 0 else i)\n",
        tests=["15", "1", "5", "30", "100"],
    ),
    dict(
        slug="so-nguyen-to", title="Kiểm tra số nguyên tố", difficulty="EASY", points=100,
        statement="Cho q số nguyên dương. Với mỗi số, in `YES` nếu là số nguyên tố, ngược lại in `NO`.",
        input_format="Dòng 1: q (1 ≤ q ≤ 50). q dòng sau, mỗi dòng một số n (1 ≤ n ≤ 2·10^9).",
        output_format="q dòng YES/NO.",
        solution="def p(n):\n    if n < 2:\n        return False\n    i = 2\n    while i * i <= n:\n"
                 "        if n % i == 0:\n            return False\n        i += 1\n    return True\n"
                 "for _ in range(int(input())):\n    print('YES' if p(int(input())) else 'NO')\n",
        tests=["3\n2\n9\n17", "2\n1\n4", "4\n97\n100\n7919\n1000000007",
               "4\n999999937\n1000000007\n1999999973\n1999999999", "5\n2\n3\n5\n25\n49"],
    ),
    dict(
        slug="xep-loai-hoc-luc", title="Xếp loại học lực", difficulty="EASY", points=100,
        statement="Cho điểm các môn của một học sinh (thang 10). Tính điểm trung bình, làm tròn 2 chữ số thập phân, rồi "
                  "xếp loại: ≥ 8.0 `Gioi`, ≥ 6.5 `Kha`, ≥ 5.0 `Trung binh`, còn lại `Yeu`. Xếp loại dựa trên điểm ĐÃ làm tròn.",
        input_format="Dòng 1: số môn n (1 ≤ n ≤ 20). Dòng 2: n số thực trong [0, 10], tối đa 2 chữ số thập phân.",
        output_format="Một dòng: điểm trung bình (đúng 2 chữ số thập phân) và xếp loại, cách nhau một dấu cách.",
        solution="from decimal import Decimal, ROUND_HALF_UP\nn = int(input())\n"
                 "a = [Decimal(x) for x in input().split()]\n"
                 "t = (sum(a) / n).quantize(Decimal('0.01'), rounding=ROUND_HALF_UP)\n"
                 "r = 'Gioi' if t >= 8 else 'Kha' if t >= Decimal('6.5') else 'Trung binh' if t >= 5 else 'Yeu'\n"
                 "print(t, r)\n",
        tests=["3\n8 9 7.5", "2\n4 5", "4\n6.5 6.5 6.5 6.5", "3\n7.99 8 8", "1\n10", "5\n0 1 2 3 4.5"],
    ),
    dict(
        slug="doi-giay", title="Đổi giây ra giờ:phút:giây", difficulty="EASY", points=100,
        statement="Cho tổng số giây s. In thời lượng dạng `HH:MM:SS` (mỗi phần 2 chữ số, giờ có thể lớn hơn 99).",
        input_format="Một số nguyên s (0 ≤ s ≤ 10^9).",
        output_format="Chuỗi HH:MM:SS.",
        solution="s = int(input())\nprint('%02d:%02d:%02d' % (s // 3600, s % 3600 // 60, s % 60))\n",
        tests=["3661", "0", "59", "86399", "360000", "1000000000"],
    ),
    dict(
        slug="nam-nhuan", title="Năm nhuận", difficulty="EASY", points=100,
        statement="Năm nhuận là năm chia hết cho 400, hoặc chia hết cho 4 nhưng không chia hết cho 100. Đếm số năm nhuận "
                  "trong đoạn [a, b].",
        input_format="Một dòng hai số nguyên a, b (1 ≤ a ≤ b ≤ 10^9).",
        output_format="Số năm nhuận trong đoạn.",
        solution="a, b = map(int, input().split())\nf = lambda y: y // 4 - y // 100 + y // 400\nprint(f(b) - f(a - 1))\n",
        tests=["2000 2024", "1900 1900", "2001 2003", "1 400", "1 1000000000", "1600 2400"],
    ),
    dict(
        slug="tong-chu-so", title="Tổng chữ số đến khi còn một chữ số", difficulty="EASY", points=100,
        statement="Cho số nguyên dương n rất lớn (dạng chuỗi). Cộng các chữ số của n, lặp lại với kết quả cho tới khi chỉ "
                  "còn một chữ số. In chữ số đó và số lần đã cộng.",
        input_format="Một dòng chứa n (1 ≤ độ dài ≤ 10000, không có số 0 ở đầu).",
        output_format="Hai số: chữ số cuối cùng và số lần cộng.",
        solution="s = input().strip()\nk = 0\nwhile len(s) > 1:\n    s = str(sum(map(int, s)))\n    k += 1\nprint(s, k)\n",
        tests=["9875", "7", "10", "999999999999", "".join(R.choice("123456789") for _ in range(10000)), "19"],
    ),
]
