#!/usr/bin/env python3
"""Ghi bảng tiến độ vào issue u-huey/elc-temp#64 từ trạng thái issue và PR. Chạy: python3 lat-cat.py"""
import json, subprocess

GO, WEB = "u-huey/elc-go", "u-huey/elc-temp"
LAYERS = ["Database", "Go API", "Next router", "Trang, admin", "Server"]
# mã bước: (tên, repo, issue, các tầng chạm tới)
STEPS = {
    "0.1": ("Go đẩy bảng redirect", GO, 44, ["Database", "Go API"]),
    "0.2": ("Next nhận bảng, chỉ ghi log", WEB, 65, ["Next router"]),
    "0.3": ("So redirect với nginx trên server", WEB, 66, ["Next router", "Server"]),
    "1.1": ("Bảng đầy đủ, nhịp", GO, 49, ["Database", "Go API"]),
    "1.2": ("Router đầy đủ, bản lưu đĩa", WEB, 73, ["Next router"]),
    "1.3": ("So toàn bộ URL", WEB, 74, ["Next router", "Server"]),
    "1.4": ("Header, log, trang kiểm URL", WEB, 67, ["Next router", "Trang, admin"]),
    "1.5": ("Bật router, rút luật nginx", WEB, 68, ["Next router", "Server"]),
    "1.6": ("Xoá live.py, timer", WEB, 69, ["Server"]),
    "1.7": ("Redirect: nháp, phiên bản", WEB, 70, ["Database", "Go API", "Trang, admin"]),
    "1.8": ("Một bảng URL", WEB, 71, ["Database", "Go API", "Next router"]),
    "1.9": ("Bỏ slug_registry", GO, 45, ["Database", "Go API"]),
    "1.10": ("Cảnh báo email, Zalo", GO, 46, ["Go API", "Server"]),
}
# lát dọc: thứ người dùng nhận được, xuyên các tầng
VERTICAL = [
    ("Đổi nội dung thì URL đúng ngay", ["0.1", "0.2", "0.3", "1.1", "1.2", "1.3", "1.5", "1.6"]),
    ("Biết router đang làm gì, hỏng thì được báo", ["1.4", "1.10"]),
    ("Sửa redirect an toàn, quay lại được", ["1.7"]),
    ("Mở trang từ một bảng duy nhất", ["1.8", "1.9"]),
]
# toàn hệ thống: số lát, phạm vi, trạng thái ghi tay
SYSTEM = [
    (1, "Cửa vào và định tuyến", "đang làm"),
    (2, "Dựng trang và cache", "chưa thiết kế"),
    (3, "Máy đọc: SEO, sitemap, llms, IndexNow", "chưa thiết kế"),
    (4, "Lead và đo lường", "chưa thiết kế"),
    (5, "Admin, đăng nhập, ghi dữ liệu", "chưa thiết kế"),
    (6, "Dữ liệu: schema, migration, backup", "chưa thiết kế"),
]


def gh(*args):
    return json.loads(subprocess.run(["gh", *args], capture_output=True, text=True, check=True).stdout)


closed, in_pr = set(), set()
for repo in (GO, WEB):
    for i in gh("issue", "list", "-R", repo, "--state", "closed", "--limit", "500", "--json", "number"):
        closed.add((repo, i["number"]))
    for pr in gh("pr", "list", "-R", repo, "--limit", "100", "--json", "closingIssuesReferences"):
        for ref in pr["closingIssuesReferences"]:
            r = ref["repository"]
            in_pr.add((f'{r["owner"]["login"]}/{r["name"]}', ref["number"]))


def mark(step):
    _, repo, n, _ = STEPS[step]
    return "✅" if (repo, n) in closed else "🔄" if (repo, n) in in_pr else "⬜"


def link(step):
    _, repo, n, _ = STEPS[step]
    return f"[{step}](https://github.com/{repo}/issues/{n}) {mark(step)}"


def done(steps):
    return f"{sum(mark(s) == '✅' for s in steps)}/{len(steps)}"


out = ["# Tiến độ lát cắt", "", "Sinh bằng `python3 lat-cat.py` (elc-go, `docs/architecture/routing/`), đừng sửa tay. ✅ xong, 🔄 đang có PR, ⬜ chưa.", "",
       "- **Lát dọc:** một kết quả dùng được, xuyên từ database tới server.",
       "- **Lát ngang:** một tầng kỹ thuật, phục vụ nhiều lát dọc.", "",
       "## Dọc nhân ngang (lát hệ thống 1)", "",
       "| Lát dọc | " + " | ".join(LAYERS) + " | Xong |", "|---" * (len(LAYERS) + 2) + "|"]
for name, steps in VERTICAL:
    cells = ["<br>".join(link(s) for s in steps if layer in STEPS[s][3]) or "" for layer in LAYERS]
    out.append(f"| {name} | " + " | ".join(cells) + f" | {done(steps)} |")
out.append("| **Xong theo tầng** | " + " | ".join(done([s for s in STEPS if l in STEPS[s][3]]) for l in LAYERS)
           + f" | **{done(list(STEPS))}** |")
out += ["", "## Từng bước", "", "| Bước | Việc | Trạng thái |", "|---|---|---|"]
out += [f"| {s} | {STEPS[s][0]} | {link(s)} |" for s in STEPS]
out += ["", "Thứ tự: 0.1 đến 0.3, rồi 1.1 đến 1.6, rồi 1.8, 1.9. 1.7 sau 1.5. 1.10 xong trước 1.5.", "",
        "## Toàn hệ thống", "", "| Lát | Phạm vi | Trạng thái |", "|---|---|---|"]
out += [f"| {n} | {name} | {state} |" for n, name, state in SYSTEM]
# chỉ thay phần giữa hai dấu mốc, giữ nguyên chữ người viết trong issue
START, END = "<!-- tien-do -->", "<!-- /tien-do -->"
body = gh("issue", "view", "64", "-R", WEB, "--json", "body")["body"]
before, _, rest = body.partition(START)
after = rest.partition(END)[2]
new = before.rstrip() + "\n\n" + START + "\n" + "\n".join(out) + "\n" + END + after
subprocess.run(["gh", "issue", "edit", "64", "-R", WEB, "--body-file", "-"], input=new, text=True, check=True)
