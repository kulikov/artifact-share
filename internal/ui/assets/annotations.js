(() => {
  const root = document.getElementById('annotations');
  if (!root) return;

  const artifactId = root.dataset.artifact;
  const version = Number(root.dataset.version);
  const currentAtLoad = Number(root.dataset.current);
  const me = root.dataset.me;
  const guestId = root.dataset.guest;
  const guestMode = Boolean(guestId);
  const draftKey = 'artifact-share-annotation-draft:' + artifactId;
  const maxQuote = 1000;
  const contextChars = 32;
  const maxFrameText = 2000000;
  const submitKey = /Mac|iPhone|iPad/.test(navigator.platform) ? '⌘↵' : 'Ctrl+↵';

  const state = {
    frame: null,
    annotations: [],
    anchors: new Map(),
    ids: new Map(),
    selection: null,
    draft: null,
    replyDrafts: new Map(),
    showResolved: false,
    nextKey: 1,
    loaded: false,
    active: null,
    ended: false
  };

  let restoredDraft = null;
  try {
    restoredDraft = JSON.parse(sessionStorage.getItem(draftKey));
    sessionStorage.removeItem(draftKey);
  } catch {
    restoredDraft = null;
  }
  let pendingBody = '';

  const repliesOf = (a) => (a._embedded && a._embedded.replies) || [];
  const guestOf = (x) => (x._embedded && x._embedded.guest) || null;
  const deletable = (x) => {
    const guest = guestOf(x);
    return guestMode ? Boolean(guest) && guest.email === me : Boolean(guest) || x.createdBy.email === me;
  };

  const viewer = () => document.querySelector('.viewer');
  const toggle = () => document.querySelector('.annotations-toggle');

  const el = (tag, className, text) => {
    const node = document.createElement(tag);
    if (className) node.className = className;
    if (text !== undefined) node.textContent = text;
    return node;
  };

  const post = (message) => {
    const frame = viewer();
    if (frame && frame.contentWindow) frame.contentWindow.postMessage(message, '*');
  };

  const call = async (op, args) => {
    const headers = { 'content-type': 'application/json' };
    if (guestMode) headers['x-artifact-share-guest'] = guestId;
    const res = await fetch('/api/v1/ops/' + op, { method: 'POST', headers, body: JSON.stringify(args) });
    const body = await res.json().catch(() => null);
    if (!res.ok || !body) {
      const error = new Error((body && body.error && body.error.message) || 'Something went wrong. Try again.');
      error.status = res.status;
      error.code = body && body.error && body.error.code;
      if (error.code === 'guest-identity-changed' || (guestMode && (res.status === 401 || (res.status === 404 && op === 'list_annotations')))) {
        state.ended = true;
        location.reload();
      }
      throw error;
    }
    return body.result;
  };

  const countCodePoints = (s) => {
    let n = 0;
    for (const _ of s) n++;
    return n;
  };
  const lastCodePoints = (s, n) => Array.from(s.slice(-2 * n)).slice(-n).join('');
  const firstCodePoints = (s, n) => Array.from(s.slice(0, 2 * n)).slice(0, n).join('');

  const commonSuffix = (a, b) => {
    let n = 0;
    while (n < a.length && n < b.length && a[a.length - 1 - n] === b[b.length - 1 - n]) n++;
    return n;
  };
  const commonPrefix = (a, b) => {
    let n = 0;
    while (n < a.length && n < b.length && a[n] === b[n]) n++;
    return n;
  };

  const anchor = (text, a) => {
    if (!a.quote) return null;

    let best = -1;
    let bestScore = -1;
    let bestContext = 0;
    for (let at = text.indexOf(a.quote); at !== -1; at = text.indexOf(a.quote, at + 1)) {
      const end = at + a.quote.length;
      const prefixScore = a.prefix ? commonSuffix(text.slice(Math.max(0, at - a.prefix.length), at), a.prefix) / a.prefix.length : 1;
      const suffixScore = a.suffix ? commonPrefix(text.slice(end, end + a.suffix.length), a.suffix) / a.suffix.length : 1;
      const positionScore = 1 - Math.min(1, Math.abs(at - a.position) / Math.max(1, text.length));
      const score = 20 * prefixScore + 20 * suffixScore + 2 * positionScore;
      if (score > bestScore) {
        best = at;
        bestScore = score;
        bestContext = (prefixScore + suffixScore) / 2;
      }
    }
    if (best < 0 || (a.version !== version && bestContext < 0.5)) return null;
    return { start: best, end: best + a.quote.length };
  };

  const icon = (shapes) => {
    const ns = 'http://www.w3.org/2000/svg';
    const svg = document.createElementNS(ns, 'svg');
    const attrs = { viewBox: '0 0 24 24', fill: 'none', stroke: 'currentColor', 'stroke-width': '2', 'stroke-linecap': 'round', 'stroke-linejoin': 'round', 'aria-hidden': 'true' };
    for (const [name, value] of Object.entries(attrs)) svg.setAttribute(name, value);
    for (const [tag, shapeAttrs] of shapes) {
      const shape = document.createElementNS(ns, tag);
      for (const [name, value] of Object.entries(shapeAttrs)) shape.setAttribute(name, value);
      svg.append(shape);
    }
    return svg;
  };

  const add = el('button', 'annotation-add annotation-ui');
  add.type = 'button';
  add.append(icon([
    ['path', { d: 'M22 17a2 2 0 0 1-2 2H6.828a2 2 0 0 0-1.414.586l-2.202 2.202A.71.71 0 0 1 2 21.286V5a2 2 0 0 1 2-2h16a2 2 0 0 1 2 2z' }],
    ['path', { d: 'M12 8v6' }],
    ['path', { d: 'M9 11h6' }]
  ]));
  add.hidden = true;
  add.setAttribute('aria-label', 'Annotate the selected text');

  const composer = el('form', 'annotation-composer annotation-ui');
  composer.hidden = true;
  const composerQuote = el('blockquote', 'annotation-quote');
  const textarea = el('textarea');
  textarea.name = 'body';
  textarea.rows = 3;
  textarea.maxLength = 4000;
  textarea.placeholder = 'Add an annotation…';
  const composerFoot = el('div', 'annotation-composer-foot');
  const composerError = el('span', 'annotation-error');
  const cancel = el('button', '', 'Cancel');
  cancel.type = 'button';
  const save = el('button', 'primary', 'Save');
  save.type = 'submit';
  const reload = el('button', '', 'Reload');
  reload.type = 'button';
  reload.hidden = true;
  composerFoot.append(el('span', 'hint', submitKey + ' to save'), composerError, reload, cancel, save);
  composer.append(composerQuote, textarea, composerFoot);

  const tip = el('div', 'annotation-tip annotation-ui');
  tip.hidden = true;
  tip.setAttribute('role', 'tooltip');
  let tipTimer = 0;

  const hideTip = () => {
    clearTimeout(tipTimer);
    tip.hidden = true;
  };

  const onHover = (h) => {
    hideTip();
    const id = h && Number.isInteger(h.key) ? state.ids.get(h.key) : null;
    const a = id && state.annotations.find((x) => x.id === id);
    const frame = frameRect();
    if (!a || !frame || !Number.isFinite(h.x) || !Number.isFinite(h.y)) return;
    if (h.x < 0 || h.y < 0 || h.x > frame.width || h.y > frame.height) return;

    tipTimer = setTimeout(() => {
      tip.textContent = a.body;
      const guest = !guestMode && guestOf(a);
      const meta = [guest ? 'Guest · ' + guest.email : byline(a)[0]];
      const replies = repliesOf(a).length;
      if (replies) meta.push(replies === 1 ? '1 reply' : replies + ' replies');
      tip.append(el('span', 'annotation-tip-meta', meta.join(' · ')));
      tip.hidden = false;
      const top = barBottom() + 4;
      const below = frame.top + h.y + 20;
      const y = below + tip.offsetHeight <= frame.bottom - 4 ? below : frame.top + h.y - tip.offsetHeight - 10;
      tip.style.left = clamp(frame.left + h.x + 10, frame.left + 4, frame.right - tip.offsetWidth - 4) + 'px';
      tip.style.top = clamp(y, top, frame.bottom - tip.offsetHeight - 4) + 'px';
    }, 450);
  };

  const panel = el('aside', 'annotations-panel annotation-ui');
  panel.hidden = true;
  panel.setAttribute('aria-label', 'Annotations');
  const panelHead = el('header');
  const resolvedLabel = el('label');
  const resolvedBox = el('input');
  resolvedBox.type = 'checkbox';
  resolvedLabel.append(resolvedBox, document.createTextNode('Show resolved'));
  const close = el('button', 'link', '×');
  close.type = 'button';
  close.setAttribute('aria-label', 'Close annotations');
  panelHead.append(el('strong', '', 'Annotations'), resolvedLabel, close);
  const panelError = el('p', 'annotation-error panel-error');
  panelError.hidden = true;
  const list = el('ol', 'annotations-list');
  panel.append(panelHead, panelError, list);

  const showError = (message) => {
    panelError.textContent = message;
    panelError.hidden = !message;
  };

  const frameRect = () => {
    const frame = viewer();
    return frame ? frame.getBoundingClientRect() : null;
  };

  const barBottom = () => {
    const bar = document.querySelector('.artifact-bar');
    return bar ? bar.getBoundingClientRect().bottom : 0;
  };

  const clamp = (value, low, high) => Math.min(Math.max(value, low), Math.max(low, high));

  const toPage = (rect) => {
    const frame = frameRect();
    if (!frame) return null;
    const page = {
      left: frame.left + rect.left,
      top: frame.top + rect.top,
      right: frame.left + rect.right,
      bottom: frame.top + rect.bottom
    };
    if (page.bottom < barBottom() || page.top > frame.bottom || page.right < frame.left || page.left > frame.right) return null;
    return page;
  };

  const hideAdd = () => {
    add.hidden = true;
  };

  const showAdd = () => {
    const page = toPage(state.selection.rect);
    const frame = frameRect();
    if (!page || !frame) {
      hideAdd();
      return;
    }

    const quoteLength = countCodePoints(state.frame.text.slice(state.selection.start, state.selection.end));
    add.disabled = quoteLength > maxQuote;
    add.title = add.disabled ? 'The selection is too long: at most ' + maxQuote + ' characters' : 'Annotate the selection';
    add.hidden = false;
    const above = page.top - add.offsetHeight - 8;
    add.style.left = clamp(page.right - 24, frame.left + 4, frame.right - add.offsetWidth - 4) + 'px';
    add.style.top = (above >= barBottom() + 4 ? above : Math.min(page.bottom + 8, frame.bottom - add.offsetHeight - 4)) + 'px';
  };

  const placeComposer = () => {
    const anchorRect = state.draft.rect;
    const frame = frameRect();
    if (!frame) return;
    const width = composer.offsetWidth;
    const height = composer.offsetHeight;
    const below = anchorRect.bottom + 10;
    const top = below + height <= innerHeight - 8 ? below : anchorRect.top - height - 10;
    composer.style.left = clamp(anchorRect.left, frame.left + 8, frame.right - width - 8) + 'px';
    composer.style.top = clamp(top, barBottom() + 8, innerHeight - height - 8) + 'px';
  };

  const draftAt = (start, end, rect) => {
    const text = state.frame.text;
    return {
      quote: text.slice(start, end),
      prefix: lastCodePoints(text.slice(Math.max(0, start - 2 * contextChars), start), contextChars),
      suffix: firstCodePoints(text.slice(end, end + 2 * contextChars), contextChars),
      position: start,
      rect
    };
  };

  const showComposer = (draft, body) => {
    state.draft = draft;
    hideAdd();
    composerQuote.textContent = draft.quote;
    composerError.textContent = '';
    reload.hidden = true;
    textarea.value = body;
    composer.hidden = false;
    placeComposer();
    textarea.focus();
  };

  const openComposer = () => {
    if (state.draft || !state.selection || !state.frame || add.disabled) return;

    const { start, end, rect } = state.selection;
    const page = toPage(rect);
    if (!page) return;

    showComposer(draftAt(start, end, page), pendingBody);
    pendingBody = '';
  };

  const restoreDraft = () => {
    const saved = restoredDraft;
    restoredDraft = null;

    const hit = typeof saved.quote === 'string' ? anchor(state.frame.text, { ...saved, version }) : null;
    const frame = frameRect();
    if (!hit || !frame || state.draft) {
      pendingBody = String(saved.body || '');
      return;
    }

    const top = barBottom() + 16;
    showComposer(draftAt(hit.start, hit.end, { left: frame.left + 16, top, right: frame.left + 16, bottom: top }), String(saved.body || ''));
  };

  const closeComposer = () => {
    state.draft = null;
    composer.hidden = true;
    textarea.value = '';
  };

  const submit = async () => {
    const body = textarea.value.trim();
    if (!body || !state.draft) {
      textarea.focus();
      return;
    }

    save.disabled = true;
    composerError.textContent = '';
    try {
      const created = await call('add_annotation', {
        id: artifactId,
        version,
        quote: state.draft.quote,
        prefix: state.draft.prefix,
        suffix: state.draft.suffix,
        position: state.draft.position,
        body
      });
      state.annotations.push(created);
      closeComposer();
      post({ artifactShareClearSelection: true });
      repaint();
    } catch (error) {
      composerError.textContent = error.message;
      reload.hidden = error.code !== 'document-updated';
    } finally {
      save.disabled = false;
    }
  };

  const stamp = (iso) => new Date(iso).toLocaleString(undefined, { month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit' });

  const setActive = (id) => {
    state.active = id;
    for (const item of list.querySelectorAll('.annotation')) {
      item.classList.toggle('is-active', item.dataset.key === String(id));
    }
  };

  const act = async (op, annotation) => {
    showError('');
    try {
      const updated = await call(op, { id: artifactId, annotationId: annotation.id });
      state.annotations = op === 'delete_annotation'
        ? state.annotations.filter((a) => a.id !== annotation.id)
        : state.annotations.map((a) => (a.id === updated.id ? updated : a));
      repaint();
    } catch (error) {
      showError(error.message);
    }
  };

  const closeMenus = () => {
    for (const menu of list.querySelectorAll('.annotation-menu')) menu.hidden = true;
  };

  const byline = (x) => [x.createdBy.name || x.createdBy.email || 'Colleague', ...(x.via === 'mcp' ? ['agent'] : []), stamp(x.createdAt)];

  const changeReplies = (id, change) => {
    state.annotations = state.annotations.map((a) => (a.id === id ? { ...a, _embedded: { ...a._embedded, replies: change(repliesOf(a)) } } : a));
  };

  const deleteReply = async (a, reply) => {
    showError('');
    try {
      await call('delete_annotation_reply', { id: artifactId, annotationId: a.id, replyId: reply.id });
      changeReplies(a.id, (replies) => replies.filter((r) => r.id !== reply.id));
      render();
    } catch (error) {
      showError(error.message);
    }
  };

  const replyFor = (a, reply) => {
    const node = el('li', 'annotation-reply');
    node.append(el('p', 'annotation-body', reply.body));

    const meta = el('div', 'annotation-meta', byline(reply).join(' · '));
    if (deletable(reply)) {
      const remove = el('button', 'annotation-reply-delete');
      remove.type = 'button';
      remove.setAttribute('aria-label', 'Delete reply');
      remove.append(icon([
        ['path', { d: 'M3 6h18' }],
        ['path', { d: 'M19 6v14a2 2 0 0 1-2 2H7a2 2 0 0 1-2-2V6' }],
        ['path', { d: 'M8 6V4a2 2 0 0 1 2-2h4a2 2 0 0 1 2 2v2' }]
      ]));
      remove.addEventListener('click', (event) => {
        event.stopPropagation();
        if (confirm('Delete this reply?')) deleteReply(a, reply);
      });
      meta.append(remove);
    }
    node.append(meta);
    return node;
  };

  const fitHeight = (input) => {
    input.style.height = 'auto';
    input.style.height = input.scrollHeight + 2 + 'px';
  };

  const replyForm = (a) => {
    const form = el('form', 'annotation-reply-form');
    const input = el('textarea');
    input.rows = 1;
    input.maxLength = 4000;
    input.placeholder = 'Reply…';
    input.dataset.annotation = a.id;
    input.value = state.replyDrafts.get(a.id) || '';
    form.classList.toggle('has-draft', Boolean(input.value));

    const foot = el('div', 'annotation-composer-foot');
    const error = el('span', 'annotation-error');
    const send = el('button', 'primary', 'Reply');
    send.type = 'submit';
    const guest = !guestMode && guestOf(a);
    foot.append(el('span', 'hint', (guest ? 'Visible to ' + guest.email + ' · ' : '') + submitKey + ' to send'), error, send);
    form.append(input, foot);

    const submitReply = async () => {
      const body = input.value.trim();
      if (!body || send.disabled) {
        input.focus();
        return;
      }

      send.disabled = true;
      error.textContent = '';
      try {
        const reply = await call('reply_annotation', { id: artifactId, annotationId: a.id, body });
        state.replyDrafts.delete(a.id);
        changeReplies(a.id, (replies) => [...replies, reply]);
        if (guestMode && a.resolvedAt) {
          state.annotations = state.annotations.map((x) => (x.id === a.id ? { ...x, resolvedAt: null, resolvedBy: null } : x));
          repaint();
        } else {
          render();
        }
      } catch (e) {
        error.textContent = e.message;
      } finally {
        send.disabled = false;
      }
    };

    form.addEventListener('submit', (event) => {
      event.preventDefault();
      submitReply();
    });
    input.addEventListener('input', () => {
      if (input.value) state.replyDrafts.set(a.id, input.value);
      else state.replyDrafts.delete(a.id);
      form.classList.toggle('has-draft', Boolean(input.value));
      fitHeight(input);
    });
    input.addEventListener('focus', () => fitHeight(input));
    input.addEventListener('keydown', (event) => {
      if (event.key === 'Enter' && (event.metaKey || event.ctrlKey)) {
        event.preventDefault();
        submitReply();
      } else if (event.key === 'Escape') {
        input.blur();
      }
    });
    return form;
  };

  const itemFor = (a) => {
    const placed = state.anchors.get(a.id);
    const detached = !a.quote || (state.frame && !placed);
    const guest = !guestMode && guestOf(a);
    const item = el('li', 'annotation');
    item.dataset.key = a.id;
    item.dataset.state = a.resolvedAt ? 'resolved' : detached ? 'detached' : 'open';

    const head = el('div', 'annotation-head');
    head.append(el('blockquote', 'annotation-quote', a.quote || 'Text removed'));

    const more = el('button', 'annotation-more');
    more.type = 'button';
    more.setAttribute('aria-label', 'Annotation actions');
    more.append(icon([
      ['circle', { cx: '12', cy: '5', r: '1' }],
      ['circle', { cx: '12', cy: '12', r: '1' }],
      ['circle', { cx: '12', cy: '19', r: '1' }]
    ]));

    const menu = el('div', 'annotation-menu');
    menu.hidden = true;
    if (!guestMode) {
      const resolve = el('button', '', a.resolvedAt ? 'Reopen' : 'Resolve');
      resolve.type = 'button';
      resolve.addEventListener('click', (event) => {
        event.stopPropagation();
        act(a.resolvedAt ? 'reopen_annotation' : 'resolve_annotation', a);
      });
      menu.append(resolve);
    }
    if (deletable(a)) {
      const remove = el('button', 'danger', 'Delete');
      remove.type = 'button';
      remove.addEventListener('click', (event) => {
        event.stopPropagation();
        closeMenus();
        if (confirm('Delete this annotation?')) act('delete_annotation', a);
      });
      menu.append(remove);
    }

    more.addEventListener('click', (event) => {
      event.stopPropagation();
      const open = menu.hidden;
      closeMenus();
      menu.hidden = !open;
    });
    if (guest) head.append(el('span', 'badge notice guest', 'Guest'));
    if (menu.childElementCount) head.append(more, menu);
    item.append(head);

    item.append(el('p', 'annotation-body', a.body));
    if (guest) item.append(el('div', 'annotation-visible', 'Visible to ' + guest.email));

    const meta = byline(a);
    if (a.version !== version) meta.push('v' + a.version);
    if (a.resolvedAt && a.resolvedBy) meta.push('resolved by ' + (a.resolvedBy.name || a.resolvedBy.email));
    item.append(el('div', 'annotation-meta', meta.join(' · ')));

    const replies = repliesOf(a);
    if (replies.length) {
      const thread = el('ol', 'annotation-replies');
      for (const reply of replies) thread.append(replyFor(a, reply));
      item.append(thread);
    }
    if (!a.resolvedAt || guestMode) item.append(replyForm(a));

    item.addEventListener('click', (event) => {
      closeMenus();
      if (event.target.closest('.annotation-reply-form')) return;
      setActive(a.id);
      if (placed && !a.resolvedAt) post({ artifactShareAnnotationFocus: placed.key });
    });
    return item;
  };

  const render = () => {
    const open = state.annotations.filter((a) => !a.resolvedAt);
    const button = toggle();
    if (button) {
      button.textContent = open.length ? 'Annotations · ' + open.length : 'Annotations';
      button.hidden = !state.loaded;
    }

    const newest = (a, b) => Date.parse(b.createdAt) - Date.parse(a.createdAt);
    const placed = open.filter((a) => state.anchors.has(a.id)).sort(newest);
    const changed = state.frame ? open.filter((a) => !state.anchors.has(a.id)).sort(newest) : [];
    const pending = state.frame ? [] : [...open].sort(newest);
    const resolved = state.showResolved ? state.annotations.filter((a) => a.resolvedAt).sort(newest) : [];

    const focused = document.activeElement;
    const typing = focused && list.contains(focused) && focused.matches('.annotation-reply-form textarea')
      ? { id: focused.dataset.annotation, start: focused.selectionStart, end: focused.selectionEnd }
      : null;

    list.replaceChildren();
    for (const a of [...placed, ...pending]) list.append(itemFor(a));
    if (changed.length) {
      list.append(el('li', 'annotations-section', 'Text changed'));
      for (const a of changed) list.append(itemFor(a));
    }
    if (resolved.length) {
      list.append(el('li', 'annotations-section', 'Resolved'));
      for (const a of resolved) list.append(itemFor(a));
    }
    if (!list.childElementCount) {
      list.append(el('li', 'annotations-empty', guestMode
        ? 'Select text and press + to comment. Only you and the team see your comments.'
        : 'Select text in the document and press + to annotate it.'));
    }
    if (state.active) setActive(state.active);
    for (const draft of list.querySelectorAll('.annotation-reply-form.has-draft textarea')) fitHeight(draft);

    const input = typing && [...list.querySelectorAll('.annotation-reply-form textarea')].find((x) => x.dataset.annotation === typing.id);
    if (input) {
      input.focus();
      input.setSelectionRange(typing.start, typing.end);
    }
  };

  const repaint = () => {
    state.anchors = new Map();
    state.ids = new Map();
    if (state.frame) {
      const ranges = [];
      for (const a of state.annotations) {
        if (a.resolvedAt) continue;
        const hit = anchor(state.frame.text, a);
        if (!hit) continue;
        const key = state.nextKey++;
        state.anchors.set(a.id, { key, start: hit.start, end: hit.end });
        state.ids.set(key, a.id);
        ranges.push({ key, start: hit.start, end: hit.end });
      }
      post({ artifactSharePaint: { seq: state.frame.seq, ranges } });
    }
    render();
  };

  const setPanel = (open) => {
    panel.hidden = !open;
    panel.style.top = barBottom() + 'px';
    document.body.classList.toggle('annotations-open', open);
    const button = toggle();
    if (button) button.setAttribute('aria-expanded', String(open));
  };

  let loading = false;
  let snapshot = '';

  const busy = () => {
    const focused = document.activeElement;
    return Boolean(state.draft) ||
      Boolean(focused && list.contains(focused) && focused.matches('textarea')) ||
      Boolean(list.querySelector('.annotation-menu:not([hidden])'));
  };

  const load = async (background) => {
    if (loading || state.ended) return;
    loading = true;
    try {
      const result = await call('list_annotations', { id: artifactId, status: 'all' });
      const latest = result._embedded ? result._embedded.currentVersion : 0;
      if (latest > currentAtLoad && version === currentAtLoad && !busy()) {
        state.ended = true;
        location.reload();
        return;
      }
      const next = JSON.stringify(result.annotations);
      if (background && (next === snapshot || busy())) return;
      snapshot = next;
      state.annotations = result.annotations;
      state.loaded = true;
      showError('');
      repaint();
    } catch (error) {
      if (background) return;
      state.loaded = true;
      showError(error.message);
      render();
    } finally {
      loading = false;
    }
  };

  const validRect = (r) => r && ['left', 'top', 'right', 'bottom'].every((k) => Number.isFinite(r[k]));

  const onSelection = (s) => {
    if (state.draft) return;
    const frame = state.frame;
    const valid = s && frame && s.seq === frame.seq && Number.isInteger(s.start) && Number.isInteger(s.end) &&
      s.start >= 0 && s.start < s.end && s.end <= frame.text.length && validRect(s.rect);
    state.selection = valid ? { start: s.start, end: s.end, rect: s.rect } : null;
    if (state.selection) showAdd();
    else hideAdd();
  };

  addEventListener('message', (event) => {
    const frame = viewer();
    const data = event.data;
    if (!frame || event.source !== frame.contentWindow || !data || typeof data !== 'object') return;

    if ('artifactShareText' in data) {
      const t = data.artifactShareText;
      if (t && Number.isInteger(t.seq) && typeof t.text === 'string' && t.text.length <= maxFrameText) {
        state.frame = { seq: t.seq, text: t.text };
        state.selection = null;
        hideAdd();
        repaint();
        if (restoredDraft && typeof restoredDraft === 'object') restoreDraft();
      }
    }

    if ('artifactShareSelection' in data) {
      hideTip();
      onSelection(data.artifactShareSelection);
    }

    if ('artifactShareAnnotationHover' in data) onHover(data.artifactShareAnnotationHover);

    if ('artifactShareAnnotationClick' in data) {
      const id = state.ids.get(data.artifactShareAnnotationClick);
      if (id) {
        setPanel(true);
        setActive(id);
        const item = list.querySelector('.is-active');
        if (item) item.scrollIntoView({ block: 'nearest', behavior: 'smooth' });
      }
    }
  });

  add.addEventListener('mousedown', (event) => {
    event.preventDefault();
    openComposer();
  });
  add.addEventListener('click', openComposer);

  composer.addEventListener('submit', (event) => {
    event.preventDefault();
    submit();
  });
  textarea.addEventListener('keydown', (event) => {
    if (event.key === 'Enter' && (event.metaKey || event.ctrlKey)) {
      event.preventDefault();
      submit();
    } else if (event.key === 'Escape') {
      closeComposer();
    }
  });
  cancel.addEventListener('click', closeComposer);
  reload.addEventListener('click', () => {
    const { quote, prefix, suffix, position } = state.draft || {};
    try {
      sessionStorage.setItem(draftKey, JSON.stringify({ quote, prefix, suffix, position, body: textarea.value }));
    } finally {
      location.reload();
    }
  });

  resolvedBox.addEventListener('change', () => {
    state.showResolved = resolvedBox.checked;
    render();
  });
  close.addEventListener('click', () => setPanel(false));
  document.addEventListener('click', closeMenus);
  document.addEventListener('keydown', (event) => {
    if (event.key === 'Escape') closeMenus();
  });

  addEventListener('resize', () => {
    hideAdd();
    if (state.draft) placeComposer();
    if (!panel.hidden) panel.style.top = barBottom() + 'px';
  });

  document.addEventListener('visibilitychange', () => {
    if (document.visibilityState === 'visible') load(true);
  });
  setInterval(() => {
    if (document.visibilityState === 'visible') load(true);
  }, 5000);

  const syncTone = () => {
    const bar = document.querySelector('.artifact-bar');
    const tone = bar && bar.dataset.tone;
    for (const node of [add, composer, panel, tip]) {
      if (tone) node.dataset.tone = tone;
      else delete node.dataset.tone;
    }
  };

  const mount = () => {
    document.body.append(add, composer, panel, tip);
    const bar = document.querySelector('.artifact-bar');
    if (bar) new MutationObserver(syncTone).observe(bar, { attributes: true, attributeFilter: ['data-tone'] });
    syncTone();
    const button = toggle();
    if (button) button.addEventListener('click', () => setPanel(panel.hidden));
    render();
  };

  if (document.readyState === 'loading') document.addEventListener('DOMContentLoaded', mount);
  else mount();

  load();
})();
