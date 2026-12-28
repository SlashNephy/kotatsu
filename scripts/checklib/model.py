"""検査の定義と結果の型。"""

from __future__ import annotations

import enum
from collections.abc import Callable, Iterable
from dataclasses import dataclass
from typing import TYPE_CHECKING

if TYPE_CHECKING:
    from checklib.context import Context


class Input(enum.Enum):
    """検査に要る入力。渡されなければ、その検査を飛ばし、飛ばしたことを結果に出す。"""

    DIFF = "a base commit (--base)"
    PR_BODY = "a pull request body (--pr-body)"


@dataclass(frozen=True)
class Finding:
    """決まりに合わない箇所。path と line は、分かるときだけ入れる。"""

    message: str
    path: str = ""
    line: int = 0
    # ログに添える、その行の内容
    text: str = ""
    # 偽なら、ログと要約だけに出し、GitHub Actions の注釈を付けない
    annotate: bool = True


@dataclass(frozen=True)
class Result:
    """検査の結果。指摘のほかに、ジョブの要約や PR のコメントも書く検査が返す。"""

    findings: Iterable[Finding] = ()
    # ジョブの要約に足す Markdown。空なら、指摘から作る
    summary: str = ""
    # PR のコメントの本文。Check の comments が真のときだけ使う。空なら、前に書いたコメントを消す
    comment: str = ""


@dataclass(frozen=True)
class Check:
    """1 つの検査。scripts/checks/ のモジュールが CHECK という名前で置く。"""

    # 確認する決まり。英語の 1 文で書く
    title: str
    # 指摘だけを返す検査は、Finding の並びをそのまま返せる
    run: Callable[[Context], Result | Iterable[Finding]]
    needs: frozenset[Input] = frozenset()
    # 真なら、指摘を警告として出すだけにし、失敗にしない
    report_only: bool = False
    # 真なら、Result の comment を PR のコメントに書く
    comments: bool = False
    # 決まりを書いた文書。指摘があるときに出す
    docs: str = ""
