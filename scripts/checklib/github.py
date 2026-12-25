"""GitHub Actions の注釈と Markdown の書き方。"""

import re


def escape(value: str, *, is_property: bool = False) -> str:
    """GitHub Actions のコマンドの値と属性をエスケープする。"""
    value = value.replace("%", "%25").replace("\r", "%0D").replace("\n", "%0A")
    return value.replace(":", "%3A").replace(",", "%2C") if is_property else value


def annotation(level: str, message: str, *, title: str, path: str = "", line: int = 0) -> str:
    """GitHub Actions の注釈の行を返す。level は error か warning。"""
    properties = {"file": path, "line": str(line) if path and line else "", "title": title}
    listed = ",".join(f"{key}={escape(value, is_property=True)}" for key, value in properties.items() if value)
    return f"::{level} {listed}::{escape(message)}"


def code(text: str) -> str:
    """text を Markdown のコードにする。囲みは、中のバッククォートの並びより長くする。"""
    fence = "`" * (max((len(run) for run in re.findall("`+", text)), default=0) + 1)
    return f"{fence} {text} {fence}"
