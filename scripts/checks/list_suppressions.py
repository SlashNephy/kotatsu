"""PR で増えた lint の抑制とテストのスキップ、検査の設定の変更を一覧に出す (#2962、docs/testing.md)。

一覧をログ、ジョブの要約、PR のコメントに出すだけで、見つけても失敗にしない。
抑制とスキップには GitHub Actions の注釈も付ける。

- 抑制とスキップは、足した行と書き換えた行から探す。同じ変更箇所 (hunk) で同じ抑制を消していれば、
  抑制の付いた行を書き換えただけなので数えない。離れた場所に移した抑制は足したものとして出す。
- 検査の設定は、ジョブや規則を消す変更も検査を弱めるので、消した行も出す。弱める変更かどうかは判定しない。
  バージョンとダイジェストだけの変更と、コメントと空行だけの変更は出さない。
"""

import os
import re
from collections import Counter
from typing import NamedTuple

from checklib import GENERATED, Check, Context, Finding, Hunk, Input, Result
from checklib.github import code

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
    r"|^scripts/(ci-changes\.sh|ci-smoke-archive\.sh|check-[^/]+|check\.py|(?:checks|checklib)/(?!test)[^/]+|list-surviving-mutants\.py|update-pr-comment\.sh)$"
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


class Suppression(NamedTuple):
    kind: str
    path: str
    line: int
    text: str
    # 行のうち、抑制の書き方から後ろ。理由のコメントも入る
    directive: str


def rules_of(directive: str) -> Counter[str]:
    """抑制の書き方を、種類と規則の名前に分ける。規則を書かない抑制は、すべての規則を抑制するので * とする。"""
    parts = [p for p in re.split(r"[\s,:=()]+", re.sub(r"^//\s+", "//", directive)) if p]
    return Counter(parts if len(parts) > 1 else [*parts, "*"])


def find_suppressions(path: str, hunks: list[Hunk]) -> list[Suppression]:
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
                    findings.append(Suppression(kind, path, number, text.strip(), directive))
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


def summarize(findings: list[Suppression], configs: dict[str, list[str]]) -> str:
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


def comment(findings: list[Suppression], configs: dict[str, list[str]]) -> str:
    """PR に書くコメントの本文を返す。"""
    if not findings and not configs:
        return ""
    out = ["検査を弱める可能性のある変更があります。", ""]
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


def run(context: Context) -> Result:
    suppressions: list[Suppression] = []
    configs: dict[str, list[str]] = {}
    for path, hunks in sorted(context.diff.hunks.items()):
        if GENERATED.search(path):
            continue
        suppressions += find_suppressions(path, hunks)
        if CONFIG.search(path) and (lines := config_changes(hunks)):
            configs[path] = lines
    # 検査の設定を別の名前に変えると、検査に使われなくなることがある
    for old, new in sorted(context.diff.renames.items()):
        if CONFIG.search(old):
            configs[old] = [f"-{old}", f"+{new}", *configs.pop(new, [])]

    findings = [Finding(f"Added {s.kind}: {s.text}", s.path, s.line, s.text) for s in suppressions]
    findings += [
        Finding(f"{len(lines)} changed line(s) in the check configuration", path, annotate=False) for path, lines in configs.items()
    ]
    if not findings:
        return Result()
    return Result(findings, summarize(suppressions, configs), comment(suppressions, configs))


CHECK = Check(
    "Added lint suppressions, test skips and check configuration changes are listed", run,
    needs=frozenset({Input.DIFF}), report_only=True, comments=True, docs="docs/testing.md",
)
