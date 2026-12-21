#!/usr/bin/env python3
"""PR で増えた lint の抑制とテストのスキップ、検査の設定の変更を一覧に出す (#2962、docs/testing.md)。

使い方: scripts/list-suppressions.py <比較の元のコミット> [コメントの出力先]

比較の元のコミットから HEAD までの差分だけを見る。コミットしていない変更は見ない。
一覧は標準出力に出し、GITHUB_STEP_SUMMARY があればジョブの要約にも書く。抑制とスキップには GitHub Actions の注釈も付ける。
出力先を渡すと、PR に書くコメントの本文を短くまとめ、そのファイルに書く。一覧が空なら、空のファイルにする。
見つけても終了コードは 0 のままにする。終了コードが 0 以外になるのは、差分を読めなかったときだけ。

- 抑制とスキップは、足した行と書き換えた行から探す。同じ変更箇所 (hunk) で同じ抑制を消していれば、
  抑制の付いた行を書き換えただけなので数えない。離れた場所に移した抑制は足したものとして出す。
- 検査の設定は、ジョブや規則を消す変更も検査を弱めるので、消した行も出す。弱める変更かどうかは判定しない。
  バージョンとダイジェストだけの変更と、コメントと空行だけの変更は出さない。
"""

import os
import re
import subprocess
import sys
from collections import Counter
from typing import NamedTuple

# 見ないファイル。生成物とビルドした成果物
SKIP = re.compile(
    r"(^|/)(generated|testdata|node_modules|__generated__)/"
    r"|\.gen\.|_gen\.go$|_enum\.go$|/sqlc/"
    r"|(^|/)mock_\w+_test\.go$"
    r"|^frontend/(public|vendor/.+/dist)/"
)

LINT = "lint suppression"
TEST = "test skip"

# (種類、対象のファイル、抑制の書き方)。文書やコメントの説明に当たらないよう、言語ごとに分ける。
# 規則の名前まで含めて当て、抑制する規則を足した変更も見つける。
RULES = [
    (LINT, re.compile(r"\.go$"), re.compile(r"//\s*nolint\b(?::[\w,-]+)?|//lint:(?:file-)?ignore\s+\S+|#nosec\b(?:\s+G\d+)*")),
    (TEST, re.compile(r"_test\.go$|^backend/internal/testutil/.*\.go$"),
     re.compile(r"\b(?:t|b|f|tb|\w+\.T\(\))\.Skip(?:f|Now)?\(")),
    (LINT, re.compile(r"\.[cm]?[jt]sx?$"),
     re.compile(r"\b(?:oxlint|eslint)-disable(?:-next-line|-line)?\b(?:(?!\s--|\*/).)*|@ts-(?:expect-error|ignore|nocheck)\b")),
    (TEST, re.compile(r"\.[cm]?[jt]sx?$"),
     re.compile(r"\b(?:test|it|describe|suite)(?:\.\w+)*\.(?:skip|skipIf|runIf|only|todo|fixme|fails|fail)\b"
                r"|\b(?:ctx|testInfo|test\.info\(\))\.(?:skip|fixme|fail)\(")),
    (LINT, re.compile(r"\.rs$"), re.compile(r"#!?\[(?:cfg_attr\(.*?,\s*)?(?:allow|expect)\([^)]*\)")),
    (TEST, re.compile(r"\.rs$"), re.compile(r"#\[(?:cfg_attr\(.*?,\s*)?ignore\b")),
    (LINT, re.compile(r"\.(?:sh|ya?ml)$|(^|/)Dockerfile[^/]*$"),
     re.compile(r"#\s*(?:shellcheck disable=\S+|hadolint ignore=\S+|zizmor: ignore\S*)|\bignore-check\.kube-linter\.io/[\w-]+")),
]

# 検査の対象、規則、必須のチェックを決めるファイル
CONFIG = re.compile(
    r"^\.github/workflows/(ci|image|scan)\.yml$"
    r"|^\.github/(actions|scan)/"
    r"|^scripts/(ci-changes\.sh|ci-smoke-archive\.sh|check-[^/]+|list-suppressions\.py|list-surviving-mutants\.py|update-pr-comment\.sh)$"
    r"|^((backend|frontend)/)?mise\.toml$|^mise\.scan\.toml$|^backend/mise\.mutation\.toml$|^frontend/mise\.mpeg2toh264\.toml$"
    r"|^backend/\.golangci\.yaml$|^backend/lint/"
    r"|^frontend/(vite\.config|playwright\.config)\.ts$|^frontend/tsconfig\.json$"
    r"|(^|/)\.(trivyignore|kube-linter)[^/]*$"
)
VERSION = re.compile(r"sha(?:256|512):[0-9a-f]+|@v?\d[\w.-]*|\bv?\d+(?:\.\d+)+[\w.-]*")
# 行全体のコメント。* で始まる行はシェルの case の条件のことがあり、/* と */ は間の設定を無効にできるので、コメントとみなさない
COMMENT = re.compile(r"^\s*(?:#(?!!)|//)")
# PR のコメントに出す抑制とスキップの件数と、1 件の文字数の上限。全件はジョブの要約に出す
MAX_COMMENT_FINDINGS = 10
MAX_COMMENT_TEXT = 100
# 1 つのファイルの設定の変更を、要約に出す行数の上限
MAX_CONFIG_LINES = 100

HUNK = re.compile(r"^@@ -(\d+)(?:,\d+)? \+(\d+)(?:,\d+)? @@")


class Hunk(NamedTuple):
    removed: list[tuple[int, str]]
    added: list[tuple[int, str]]


class Finding(NamedTuple):
    kind: str
    path: str
    line: int
    text: str
    # 行のうち、抑制の書き方から後ろ。理由のコメントも入る
    directive: str


def read_diff(base: str) -> tuple[dict[str, list[Hunk]], dict[str, str]]:
    """base から HEAD までの変更箇所をファイルごとに返し、名前を変えたファイルの元のパスと新しいパスの組も返す。

    消したファイルの変更箇所は元のパスで返す。
    """
    # 手元の git の設定 (パスの引用、接頭辞、外部の diff) で、差分の形が変わらないようにする。
    # ファイルを移しただけの変更で中の抑制を数えないよう、名前の変更を検出する
    out = subprocess.run(
        ["git", "-c", "core.quotePath=false", "diff", "--no-ext-diff", "--no-textconv", "--src-prefix=a/", "--dst-prefix=b/",
         "-U0", "--no-color", "--inter-hunk-context=0", "--find-renames", base, "HEAD"],
        check=True, stdout=subprocess.PIPE,
    ).stdout.decode("utf-8", errors="replace")
    result: dict[str, list[Hunk]] = {}
    renames: dict[str, str] = {}
    path = renamed_from = ""
    in_header = False
    old = new = 0
    for line in out.split("\n"):
        # ファイルの見出しは diff --git から最初の @@ までの間だけにある。内容の行が「++ 」で始まっても、見出しと取り違えない
        if line.startswith("diff --git "):
            in_header, path = True, ""
        elif in_header and line.startswith("rename from "):
            renamed_from = line.removeprefix("rename from ")
        elif in_header and line.startswith("rename to "):
            renames[renamed_from] = line.removeprefix("rename to ")
        elif in_header and line.startswith(("--- a/", "+++ b/")):
            # 空白を含むパスには、git が末尾にタブを付ける
            path = line[6:].rstrip("\t")
        elif m := HUNK.match(line):
            in_header = False
            old, new = int(m.group(1)), int(m.group(2))
            result.setdefault(path, []).append(Hunk([], []))
        elif in_header:
            continue
        elif line.startswith("-"):
            result[path][-1].removed.append((old, line[1:].rstrip("\r")))
            old += 1
        elif line.startswith("+"):
            result[path][-1].added.append((new, line[1:].rstrip("\r")))
            new += 1
    return result, renames


def rules_of(directive: str) -> Counter[str]:
    """抑制の書き方を、種類と規則の名前に分ける。規則を書かない抑制は、すべての規則を抑制するので * とする。"""
    parts = [p for p in re.split(r"[\s,:=()]+", re.sub(r"^//\s+", "//", directive)) if p]
    return Counter(parts if len(parts) > 1 else [*parts, "*"])


def find_suppressions(path: str, hunks: list[Hunk]) -> list[Finding]:
    """足した行と書き換えた行にある、抑制とスキップを返す。"""
    findings = []
    for kind, target, pattern in RULES:
        if not target.search(path):
            continue
        for hunk in hunks:
            # 規則を減らしただけの抑制を数えないよう、規則ごとに比較する
            kept: Counter[str] = Counter()
            for _, text in hunk.removed:
                for m in pattern.finditer(text):
                    kept += rules_of(m.group())
            for number, text in hunk.added:
                directive = None
                for m in pattern.finditer(text):
                    rules = rules_of(m.group())
                    if directive is None and not rules <= kept:
                        directive = text[m.start():].strip()
                    kept -= rules
                if directive is not None:
                    findings.append(Finding(kind, path, number, text.strip(), directive))
    return sorted(findings, key=lambda f: f.line)


def config_changes(hunks: list[Hunk]) -> list[str]:
    """検査の設定の変更を、差分の形の行で返す。バージョンだけの変更と、コメントと空行は除く。"""
    lines = []
    for hunk in hunks:
        removed = [text for _, text in hunk.removed if text.strip() and not COMMENT.match(text)]
        added = [text for _, text in hunk.added if text.strip() and not COMMENT.match(text)]
        if [VERSION.sub("", t) for t in removed] == [VERSION.sub("", t) for t in added]:
            continue
        lines += [f"-{t}" for t in removed] + [f"+{t}" for t in added]
    return lines


def escape(value: str, *, is_property: bool = False) -> str:
    """GitHub Actions のコマンドの値と属性をエスケープする。"""
    value = value.replace("%", "%25").replace("\r", "%0D").replace("\n", "%0A")
    return value.replace(":", "%3A").replace(",", "%2C") if is_property else value


def code(text: str) -> str:
    """text を Markdown のコードにする。囲みは、中のバッククォートの並びより長くする。"""
    fence = "`" * (max((len(run) for run in re.findall("`+", text)), default=0) + 1)
    return f"{fence} {text} {fence}"


def summarize(findings: list[Finding], configs: dict[str, list[str]]) -> str:
    out = ["### Changes that may weaken the checks", ""]
    for kind in (LINT, TEST):
        rows = [f for f in findings if f.kind == kind]
        out += [f"#### Added {kind}s: {len(rows)}", ""]
        out += [f"- {code(f'{f.path}:{f.line}')}: {code(f.text)}" for f in rows]
        out += [""] if rows else []
    out += [f"#### Changed check configurations: {len(configs)}", ""]
    for path, lines in configs.items():
        shown = lines[:MAX_CONFIG_LINES]
        fence = "`" * max([3, *(len(run) + 1 for text in shown for run in re.findall("`+", text))])
        out += [f"- {code(path)}", "", f"{fence}diff", *shown, fence, ""]
        if len(lines) > len(shown):
            out += [f"{len(lines) - len(shown)} more line(s) are not shown.", ""]
    return "\n".join(out) + "\n"


def comment(findings: list[Finding], configs: dict[str, list[str]]) -> str:
    """PR に書くコメントの本文を返す。1 行目の HTML のコメントは、書いたコメントを次の実行で探すのに使う。"""
    if not findings and not configs:
        return ""
    out = ["<!-- list-suppressions -->", "検査を弱める可能性のある変更があります。", ""]
    labels = {LINT: "lint の抑制", TEST: "テストのスキップ"}
    for f in findings[:MAX_COMMENT_FINDINGS]:
        text = f.directive if len(f.directive) <= MAX_COMMENT_TEXT else f.directive[:MAX_COMMENT_TEXT] + "…"
        out.append(f"- {labels[f.kind]}: {code(f'{f.path}:{f.line}')} {code(text)}")
    if len(findings) > MAX_COMMENT_FINDINGS:
        out.append(f"- ほかに抑制とスキップが {len(findings) - MAX_COMMENT_FINDINGS} 件")
    if configs:
        out.append(f"- 検査の設定の変更: {', '.join(code(path) for path in configs)}")
    if run_id := os.environ.get("GITHUB_RUN_ID"):
        url = f"{os.environ['GITHUB_SERVER_URL']}/{os.environ['GITHUB_REPOSITORY']}/actions/runs/{run_id}"
        out += ["", f"[詳細]({url})"]
    return "\n".join(out) + "\n"


def main() -> int:
    if len(sys.argv) not in (2, 3):
        print(__doc__.strip().split("\n")[2], file=sys.stderr)
        return 2
    findings: list[Finding] = []
    configs: dict[str, list[str]] = {}
    changes, renames = read_diff(sys.argv[1])
    for path, hunks in sorted(changes.items()):
        if SKIP.search(path):
            continue
        findings += find_suppressions(path, hunks)
        if CONFIG.search(path) and (lines := config_changes(hunks)):
            configs[path] = lines
    # 検査の設定を別の名前に変えると、検査に使われなくなることがある
    for old, new in sorted(renames.items()):
        if CONFIG.search(old):
            configs[old] = [f"-{old}", f"+{new}", *configs.pop(new, [])]

    for f in findings:
        print(f"::warning file={escape(f.path, is_property=True)},line={f.line},title=Added {f.kind}::{escape(f.text)}")
        print(f"{f.path}:{f.line}: {f.text}")
    for path, lines in configs.items():
        print(f"{path}: {len(lines)} changed line(s) in the check configuration")
    print(f"\n{len(findings)} added suppression(s) or skip(s), {len(configs)} changed check configuration(s).")

    if summary := os.environ.get("GITHUB_STEP_SUMMARY"):
        with open(summary, "a", encoding="utf-8") as file:
            file.write(summarize(findings, configs))
    if len(sys.argv) == 3:
        with open(sys.argv[2], "w", encoding="utf-8") as file:
            file.write(comment(findings, configs))
    return 0


if __name__ == "__main__":
    sys.exit(main())
