(() => {
  if (parent === window || !document.body) return;

  const skipped = new Set(['script', 'style', 'noscript', 'template', 'textarea']);
  const blocks = new Set([
    'address', 'article', 'aside', 'blockquote', 'br', 'caption', 'dd', 'details', 'dialog', 'div', 'dl', 'dt',
    'fieldset', 'figcaption', 'figure', 'footer', 'form', 'h1', 'h2', 'h3', 'h4', 'h5', 'h6', 'header', 'hr', 'li',
    'main', 'nav', 'ol', 'p', 'pre', 'section', 'summary', 'table', 'tbody', 'td', 'tfoot', 'th', 'thead', 'tr', 'ul'
  ]);
  const spaces = new Set([' ', '\t', '\n', '\r', '\f', '\v', '\u00a0']);

  const sheet = new CSSStyleSheet();
  sheet.replaceSync(
    '::highlight(artifact-share-annotation){background-color:rgba(255,196,0,.34)}' +
    '::highlight(artifact-share-annotation-focus){background-color:rgba(255,150,0,.62)}'
  );
  const highlights = typeof Highlight === 'function' && CSS.highlights && CSS.supports('selector(::highlight(x))') ? CSS.highlights : null;

  let seq = 0;
  let text = '';
  let segments = [];
  let painted = null;
  let ranges = new Map();
  let focusTimer = 0;

  const index = () => {
    const parts = [];
    const found = [];
    let length = 0;
    let pending = false;

    const visit = (node) => {
      if (node.nodeType === Node.TEXT_NODE) {
        const data = node.data;
        let chunk = '';
        const raw = [];
        for (let i = 0; i < data.length; i++) {
          if (spaces.has(data[i])) {
            pending = true;
            continue;
          }
          if (pending && length + chunk.length > 0) {
            chunk += ' ';
            raw.push(i);
          }
          pending = false;
          chunk += data[i];
          raw.push(i);
        }
        if (chunk) {
          found.push({ node, start: length, raw });
          parts.push(chunk);
          length += chunk.length;
        }
        return;
      }
      if (node.nodeType !== Node.ELEMENT_NODE || skipped.has(node.localName)) return;

      const block = blocks.has(node.localName);
      if (block) pending = true;
      for (let child = node.firstChild; child; child = child.nextSibling) visit(child);
      if (block) pending = true;
    };

    visit(document.body);
    return { text: parts.join(''), segments: found };
  };

  const segmentAt = (offset) => {
    let lo = 0;
    let hi = segments.length - 1;
    while (lo < hi) {
      const mid = (lo + hi + 1) >> 1;
      if (segments[mid].start <= offset) lo = mid;
      else hi = mid - 1;
    }
    return segments[lo];
  };

  const toRange = (start, end) => {
    if (!segments.length || start >= end || end > text.length) return null;
    const first = segmentAt(start);
    const last = segmentAt(end - 1);
    const range = document.createRange();
    range.setStart(first.node, first.raw[start - first.start]);
    range.setEnd(last.node, last.raw[end - 1 - last.start] + 1);
    return range;
  };

  const toOffset = (container, offset) => {
    const probe = document.createRange();
    probe.setStart(container, offset);

    let lo = 0;
    let hi = segments.length;
    while (lo < hi) {
      const mid = (lo + hi) >> 1;
      const seg = segments[mid];
      const after = seg.node === container
        ? seg.raw[seg.raw.length - 1] >= offset
        : probe.comparePoint(seg.node, 0) >= 0;
      if (after) hi = mid;
      else lo = mid + 1;
    }
    if (lo === segments.length) return text.length;

    const seg = segments[lo];
    if (seg.node !== container) return seg.start;
    const k = seg.raw.findIndex((raw) => raw >= offset);
    return seg.start + (k < 0 ? seg.raw.length : k);
  };

  const post = (message) => parent.postMessage(message, '*');

  const paint = () => {
    if (!painted) return;
    ranges = new Map();
    for (const { key, start, end } of painted) {
      const range = toRange(start, end);
      if (range) ranges.set(key, range);
    }
    if (!highlights) return;
    if (!document.adoptedStyleSheets.includes(sheet)) {
      document.adoptedStyleSheets = [...document.adoptedStyleSheets, sheet];
    }
    highlights.set('artifact-share-annotation', new Highlight(...ranges.values()));
  };

  const rebuild = () => {
    const next = index();
    segments = next.segments;
    if (next.text === text && seq > 0) {
      paint();
      return;
    }
    text = next.text;
    seq += 1;
    painted = null;
    post({ artifactShareText: { seq, text } });

    const selection = getSelection();
    if (selection && !selection.isCollapsed) reportSelection();
  };

  let selectionTimer = 0;
  const reportSelection = () => {
    selectionTimer = 0;
    const selection = getSelection();
    if (!selection || selection.rangeCount === 0 || selection.isCollapsed) {
      post({ artifactShareSelection: null });
      return;
    }

    const range = selection.getRangeAt(0);
    let start = 0;
    let end = 0;
    try {
      start = toOffset(range.startContainer, range.startOffset);
      end = toOffset(range.endContainer, range.endOffset);
    } catch {
      post({ artifactShareSelection: null });
      return;
    }
    while (start < end && text[start] === ' ') start++;
    while (end > start && text[end - 1] === ' ') end--;
    const rects = range.getClientRects();
    const rect = rects.length ? rects[rects.length - 1] : range.getBoundingClientRect();
    if (end <= start || !rect) {
      post({ artifactShareSelection: null });
      return;
    }

    post({ artifactShareSelection: { seq, start, end, rect: { left: rect.left, top: rect.top, right: rect.right, bottom: rect.bottom } } });
  };
  const scheduleSelection = () => {
    clearTimeout(selectionTimer);
    selectionTimer = setTimeout(reportSelection, 120);
  };

  const keyAt = (x, y) => {
    if (!highlights) return null;
    for (const [key, range] of ranges) {
      for (const r of range.getClientRects()) {
        if (x >= r.left && x <= r.right && y >= r.top && y <= r.bottom) return key;
      }
    }
    return null;
  };

  addEventListener('message', (event) => {
    if (event.source !== parent || !event.data || typeof event.data !== 'object') return;
    const data = event.data;

    if (data.artifactSharePaint && data.artifactSharePaint.seq === seq && Array.isArray(data.artifactSharePaint.ranges)) {
      painted = data.artifactSharePaint.ranges;
      paint();
    }

    if (Number.isInteger(data.artifactShareAnnotationFocus)) {
      const range = ranges.get(data.artifactShareAnnotationFocus);
      if (!range) return;
      const target = range.startContainer.nodeType === Node.ELEMENT_NODE ? range.startContainer : range.startContainer.parentElement;
      if (target) target.scrollIntoView({ block: 'center', behavior: 'smooth' });
      if (!highlights) return;
      highlights.set('artifact-share-annotation-focus', new Highlight(range));
      clearTimeout(focusTimer);
      focusTimer = setTimeout(() => highlights.delete('artifact-share-annotation-focus'), 1600);
    }

    if (data.artifactShareClearSelection) {
      const selection = getSelection();
      if (selection) selection.removeAllRanges();
    }
  });

  document.addEventListener('selectionchange', scheduleSelection);
  addEventListener('scroll', () => {
    const selection = getSelection();
    if (selection && !selection.isCollapsed) scheduleSelection();
  }, { capture: true, passive: true });
  addEventListener('resize', scheduleSelection);
  document.addEventListener('click', (event) => {
    const selection = getSelection();
    if (selection && !selection.isCollapsed) return;
    const key = keyAt(event.clientX, event.clientY);
    if (key !== null) post({ artifactShareAnnotationClick: key });
  });

  let hovered = null;
  let hoverQueued = false;
  let pointer = { x: 0, y: 0 };
  const reportHover = () => {
    hoverQueued = false;
    const key = keyAt(pointer.x, pointer.y);
    if (key === hovered) return;
    hovered = key;
    post({ artifactShareAnnotationHover: key === null ? null : { key, x: pointer.x, y: pointer.y } });
  };
  document.addEventListener('mousemove', (event) => {
    pointer = { x: event.clientX, y: event.clientY };
    if (!hoverQueued) {
      hoverQueued = true;
      requestAnimationFrame(reportHover);
    }
  }, { passive: true });
  document.addEventListener('mouseleave', () => {
    pointer = { x: -1, y: -1 };
    reportHover();
  });

  let mutationTimer = 0;
  new MutationObserver(() => {
    if (mutationTimer) return;
    mutationTimer = setTimeout(() => {
      mutationTimer = 0;
      rebuild();
    }, 300);
  }).observe(document.documentElement, { childList: true, subtree: true, characterData: true });

  addEventListener('load', rebuild);
  rebuild();
})();
