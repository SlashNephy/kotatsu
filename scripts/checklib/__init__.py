"""決まりの検査 (scripts/checks/) が使う、共通の型と差分の読み取り。"""

from checklib.context import Context
from checklib.gitdiff import GENERATED, Diff, Hunk
from checklib.model import Check, Finding, Input, Result

__all__ = ["GENERATED", "Check", "Context", "Diff", "Finding", "Hunk", "Input", "Result"]
