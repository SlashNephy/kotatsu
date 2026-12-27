"""ボタンや状態の名前を、「消す」「やめる」のような和語や説明調で書いていないかを確認する (#2976、docs/design-system/README.md)。

名前と、文やスイッチの文言を区別できないので、短く、句読点と差し込みのない文言だけを見て、警告だけを出す。
"""

import json
import re
from collections.abc import Iterator

from checklib import Check, Context, Finding

MESSAGES = "frontend/src/i18n/ja.json"
# 「取り消す」は定着した語なので当てない
LABEL = re.compile(r"(?:(?<!り)消す|足す|外す|やめる|片付ける|[しみけり]直す)$")
SENTENCE = re.compile(r"[。、]|\{\{")
LABEL_LENGTH = 20


def labels(messages: dict, prefix: str = "") -> Iterator[tuple[str, str]]:
    """文言を、キーと値の組で返す。"""
    for key, value in messages.items():
        if isinstance(value, dict):
            yield from labels(value, f"{prefix}{key}.")
        else:
            yield prefix + key, value


def run(context: Context) -> Iterator[Finding]:
    text = context.read(MESSAGES)
    if text is None:
        yield Finding("the messages of the screens are not found", MESSAGES)
        return
    lines = text.splitlines()
    for key, value in labels(json.loads(text)):
        if len(value) > LABEL_LENGTH or SENTENCE.search(value) or not LABEL.search(value):
            continue
        entry = f"{json.dumps(key.split('.')[-1])}: {json.dumps(value, ensure_ascii=False)}"
        number = next((i for i, line in enumerate(lines, 1) if entry in line), 0)
        yield Finding(f"Name {key} with a noun or a common term such as 削除 and 追加", MESSAGES, number, value)


CHECK = Check("Labels are nouns or common terms", run, report_only=True, docs="docs/design-system/README.md")
