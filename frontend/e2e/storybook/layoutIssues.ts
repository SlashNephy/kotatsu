// findLayoutIssues は、roots のそれぞれの中で、横にはみ出した要素、縮んで読めない要素、重なった要素を探し、見つけたものの説明を返す (#2967)。
// ブラウザの中で実行する (locator.evaluateAll に渡す) ので、この関数の外にあるものを参照しない。
export function findLayoutIssues(roots: Element[]): string[] {
  type Rect = { left: number; top: number; right: number; bottom: number };
  // tolerance は、小数の座標の丸めで出る差 (px)。これを超えたものだけを数える。
  const tolerance = 1;
  const issues: string[] = [];

  const describe = (element: Element) => {
    const text = (element.textContent ?? '').trim().slice(0, 30);

    return `<${element.tagName.toLowerCase()}> "${text}"`;
  };
  const intersect = (a: Rect, b: Rect): Rect => ({
    left: Math.max(a.left, b.left),
    top: Math.max(a.top, b.top),
    right: Math.min(a.right, b.right),
    bottom: Math.min(a.bottom, b.bottom),
  });
  const isLargerThanTolerance = (rect: Rect) =>
    rect.right - rect.left > tolerance && rect.bottom - rect.top > tolerance;

  // visibleRect は、rect のうち、root までの祖先に切り取られずに見えている範囲を返す。
  const visibleRect = (rect: Rect, parent: Element, root: Element) => {
    let visible = rect;
    for (let element: Element | null = parent; element !== null; element = element.parentElement) {
      const style = getComputedStyle(element);
      // インラインの要素には overflow が効かない。clip は片方の向きだけを切り取れるので、横と縦を分けて見る。
      if (style.display !== 'inline') {
        const box = element.getBoundingClientRect();
        const clipsX = style.overflowX !== 'visible';
        const clipsY = style.overflowY !== 'visible';
        visible = intersect(visible, {
          left: clipsX ? box.left : -Infinity,
          top: clipsY ? box.top : -Infinity,
          right: clipsX ? box.right : Infinity,
          bottom: clipsY ? box.bottom : Infinity,
        });
      }
      if (element === root) {
        break;
      }
    }

    return visible;
  };

  // isLayered は、要素が、ほかの要素に重ねるために絶対配置した枠の中にあるかを返す (サムネイルの上のバッジなど)。
  const isLayered = (parent: Element, root: Element) => {
    for (
      let element: Element | null = parent;
      element !== null && element !== root;
      element = element.parentElement
    ) {
      if (['absolute', 'fixed'].includes(getComputedStyle(element).position)) {
        return true;
      }
    }

    return false;
  };

  const checkOverflow = (root: Element) => {
    for (const element of [root, ...root.querySelectorAll('*')]) {
      if (!(element instanceof HTMLElement)) {
        continue;
      }
      const style = getComputedStyle(element);
      if (
        // 幅を持たない要素と、読み上げのためだけに残した 1px の要素。
        element.clientWidth <= 1 ||
        // 横にスクロールして読める要素。
        style.overflowX === 'auto' ||
        style.overflowX === 'scroll'
      ) {
        continue;
      }
      if (element.scrollWidth <= element.clientWidth + tolerance) {
        continue;
      }
      const label = `${describe(element)} scrollWidth=${element.scrollWidth} clientWidth=${element.clientWidth}`;
      // contentWidth は、clientWidth から左右の余白を除いた、文字に使える幅。
      const contentWidth =
        element.clientWidth -
        Number.parseFloat(style.paddingLeft) -
        Number.parseFloat(style.paddingRight);
      // text-overflow は、overflow が visible の要素では効かない。
      if (style.textOverflow !== 'ellipsis' || style.overflowX === 'visible') {
        issues.push(`overflow: ${label}`);
      } else if (contentWidth < 2 * Number.parseFloat(style.fontSize)) {
        // 省略の表示を意図した要素でも、2 文字分の幅がなければ、省略記号のほかに何も読めない。
        issues.push(`unreadable: ${label}`);
      }
    }
  };

  // partsOf は、root の中で見えている文字、画像、アイコンの範囲を集める。文字は、折り返した行ごとに分ける。
  const partsOf = (root: Element) => {
    const parts: { owner: Node; label: string; rect: Rect }[] = [];
    const add = (owner: Node, parent: Element, label: string, rect: Rect) => {
      const visible = visibleRect(rect, parent, root);
      if (isLargerThanTolerance(visible)) {
        parts.push({ owner, label, rect: visible });
      }
    };
    const walker = document.createTreeWalker(root, NodeFilter.SHOW_ELEMENT | NodeFilter.SHOW_TEXT);
    for (let node = walker.nextNode(); node !== null; node = walker.nextNode()) {
      const parent = node.parentElement;
      if (parent === null || parent.closest('svg') !== null) {
        continue;
      }
      if (node instanceof Element) {
        if (['img', 'svg'].includes(node.tagName.toLowerCase()) && !isLayered(node, root)) {
          add(node, parent, describe(node), node.getBoundingClientRect());
        }
      } else if (node.textContent?.trim() !== '' && !isLayered(parent, root)) {
        const range = document.createRange();
        range.selectNodeContents(node);
        const fontSize = Number.parseFloat(getComputedStyle(parent).fontSize);
        for (const line of range.getClientRects()) {
          // 行の矩形の高さはフォントの余白を含み、行間より高いことがあるので、文字の大きさの高さに縮める。
          const margin = Math.max((line.height - fontSize) / 2, 0);
          add(node, parent, describe(parent), {
            left: line.left,
            top: line.top + margin,
            right: line.right,
            bottom: line.bottom - margin,
          });
        }
      }
    }

    return parts;
  };

  const checkOverlap = (parts: { owner: Node; label: string; rect: Rect }[]) => {
    parts.forEach((a, index) => {
      for (const b of parts.slice(index + 1)) {
        if (a.owner !== b.owner && isLargerThanTolerance(intersect(a.rect, b.rect))) {
          issues.push(`overlap: ${a.label} and ${b.label}`);
        }
      }
    });
  };

  for (const root of roots) {
    checkOverflow(root);
    checkOverlap(partsOf(root));
  }
  // 並んだ部品どうしも重ならない。
  checkOverlap(
    roots.map((root) => ({
      owner: root,
      label: describe(root),
      rect: root.getBoundingClientRect(),
    })),
  );

  return issues;
}
