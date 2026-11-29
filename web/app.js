'use strict';

// Pages:
//   /admin/<key>       owner's page: every event, copy / re-randomize links, upload
//   /admin/<key>/edit  edit one event (?path=): title, caption, cover, photos
//   /admin/<key>/trash deleted events and photos: restore or delete for good
//   /s/<token>         the page you share: full-screen cover of that event only
//   /s/<token>/all     that event's photos by day
// Tokens are random, so a link says nothing about the event, and re-randomizing
// a token makes the old link (and its image URLs) stop working.

// ---------- helpers ----------
const $ = (id) => document.getElementById(id);
const app = $('app');

function h(tag, attrs = {}, ...kids) {
  const el = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs)) {
    if (v == null || v === false) continue;
    if (k === 'class') el.className = v;
    else if (k === 'style') el.style.cssText = v;
    else if (k.startsWith('on')) el.addEventListener(k.slice(2), v);
    else el.setAttribute(k, v === true ? '' : v);
  }
  for (const kid of kids.flat()) {
    if (kid == null || kid === false) continue;
    el.append(kid instanceof Node ? kid : document.createTextNode(String(kid)));
  }
  return el;
}

// Image URLs carry the credential of the current page (share token or admin key).
let auth = '';
const eventURL = (t) => '/s/' + t;
const timelineURL = (t, key) => '/s/' + t + '/all' + (key ? '?photo=' + key : '');
const wallSrc = (k) => `/img/${auth}/${k}/w`;
const thumbSrc = (k) => `/img/${auth}/${k}/t`;
const largeSrc = (k) => `/img/${auth}/${k}/l`;
const origSrc = (k) => `/img/${auth}/${k}/o`;
const num = (n) => n.toLocaleString('th-TH');
const randomSeed = () => Math.floor(Math.random() * 2 ** 32);

const dayFmt = new Intl.DateTimeFormat('th-TH', { weekday: 'long', day: 'numeric', month: 'long', year: 'numeric' });
const shortDayFmt = new Intl.DateTimeFormat('th-TH', { day: 'numeric', month: 'short', year: '2-digit' });
const rangeFmt = new Intl.DateTimeFormat('th-TH', { day: 'numeric', month: 'short', year: 'numeric' });
const parseDay = (d) => new Date(d + 'T00:00:00');
const fmtDay = (d) => dayFmt.format(parseDay(d));
const dayRange = (a, b) => (!a ? '' : a === b ? rangeFmt.format(parseDay(a)) : `${rangeFmt.format(parseDay(a))} – ${rangeFmt.format(parseDay(b))}`);

async function api(url, opts) {
  const r = await fetch(url, opts);
  if (!r.ok) throw new Error((await r.text()) || r.statusText);
  return r.json();
}

function fadeImg(src, alt = '') {
  const img = h('img', { src, alt, loading: 'lazy', decoding: 'async' });
  const show = () => img.classList.add('in');
  img.addEventListener('load', show);
  img.addEventListener('error', show);
  return img;
}

// gridImg picks the smallest stored size that is still sharp for this screen:
// plain screens get the 480px "w" image, high-density screens (phones,
// retina laptops) the 720px "t" one. rowH is the row height in CSS px on
// desktop / mobile; tiles may stretch up to ~40% to fill a row.
function gridImg(p, rowDesktop, rowMobile) {
  const img = fadeImg(thumbSrc(p.k), p.n);
  const widthAt = (limit) => (p.w >= p.h ? Math.min(limit, p.w) : Math.round(Math.min(limit, p.h) * p.w / p.h));
  const ar = p.w / p.h;
  img.srcset = `${wallSrc(p.k)} ${widthAt(480)}w, ${thumbSrc(p.k)} ${widthAt(720)}w`;
  img.sizes = `(max-width: 640px) ${Math.round(ar * rowMobile * 1.4)}px, ${Math.round(ar * rowDesktop * 1.4)}px`;
  return img;
}

// Only break lines at the spaces the user typed (Thai has none between words).
const words = (s) => s.split(' ').flatMap((w, i) => [i ? ' ' : null, h('span', { class: 'w' }, w)]);

// ---------- toast ----------
let toastTimer;
function toast(text, progress) {
  clearTimeout(toastTimer);
  $('toast').hidden = false;
  $('toastText').textContent = text;
  const bar = $('toastBar').parentElement;
  bar.hidden = progress == null;
  if (progress != null) $('toastBar').style.width = Math.round(progress * 100) + '%';
  else toastTimer = setTimeout(() => ($('toast').hidden = true), 3500);
}

// ---------- header ----------
function setHeader(left = [], actions = []) {
  $('headLeft').replaceChildren(...left);
  $('actions').replaceChildren(...actions);
}

const button = (icon, label, onclick, cls = '') =>
  h('button', { class: 'btn ' + cls, onclick, title: label }, icon, h('span', { class: 'label' }, label));

// ---------- router ----------
let current = null;

function route() {
  closeLightbox();
  current?.unmount?.();
  document.body.classList.remove('on-hero');
  app.replaceChildren();
  const url = location.pathname + location.search;
  const [kind, id, sub] = location.pathname.split('/').filter(Boolean);
  auth = id || '';
  if (kind === 's' && id && !sub) eventPage(url, id);
  else if (kind === 's' && id && sub === 'all') timelinePage(url, id, new URLSearchParams(location.search).get('photo'));
  else if (kind === 'admin' && id && !sub) indexPage(url, id);
  else if (kind === 'admin' && id && sub === 'edit') editPage(url, id, new URLSearchParams(location.search).get('path') || '');
  else if (kind === 'admin' && id && sub === 'trash') trashPage(url, id);
  else showError(newPage(url), new Error('ไม่พบหน้านี้'));
}

function navigate(url) {
  history.pushState(null, '', url);
  route();
  scrollTo(0, 0);
}

document.addEventListener('click', (e) => {
  const a = e.target.closest('a[data-link]');
  if (!a || e.defaultPrevented || e.button !== 0 || e.ctrlKey || e.metaKey || e.shiftKey || e.altKey) return;
  e.preventDefault();
  navigate(a.getAttribute('href'));
});
addEventListener('popstate', route);

function newPage(url) {
  const page = { url, el: h('div', { class: 'page' }, h('div', { class: 'loading' }, 'กำลังโหลด…')) };
  current = page;
  app.append(page.el);
  return page;
}

function showError(page, err) {
  setHeader();
  document.title = 'ไม่พบหน้านี้';
  page.el.replaceChildren(h('div', { class: 'empty gone' },
    h('div', { class: 'gone-icon' }, '⌁'),
    h('p', { class: 'gone-title' }, err.message || String(err)),
    h('p', {}, 'ถ้าได้ลิงก์มาจากคนอื่น ลองขอลิงก์ใหม่จากเจ้าของงาน')));
}

// ---------- owner pages ----------
let shareBase = location.origin;
let adminKey = '';
const adminAPI = (p) => `/api/admin/${adminKey}/${p}`;
const adminURL = (p = '') => `/admin/${adminKey}${p}`;
const editURL = (path) => adminURL('/edit?path=' + encodeURIComponent(path));
const post = (p, body) => api(adminAPI(p), { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) });

// Share links must work on other devices, so never hand out "localhost".
function setShareBase(urls) {
  const local = ['localhost', '127.0.0.1', '[::1]'].includes(location.hostname);
  shareBase = local && urls?.length ? urls[0] : location.origin;
}

// ask shows a modal dialog. onOk may throw to keep it open and show the error.
// Resolves to onOk's result (or true), or false when cancelled.
function ask({ title, body = [], ok = 'ตกลง', danger = false, onOk }) {
  return new Promise((resolve) => {
    const err = h('p', { class: 'error' });
    const okBtn = h('button', { value: 'ok', class: 'btn ' + (danger ? 'danger' : 'primary') }, ok);
    const form = h('form', { method: 'dialog' },
      h('h3', {}, title), ...body, err,
      h('div', { class: 'row' }, h('button', { value: 'cancel', formnovalidate: true, class: 'btn ghost' }, 'ยกเลิก'), okBtn));
    const dlg = h('dialog', {}, form);
    form.addEventListener('submit', async (e) => {
      if (e.submitter?.value !== 'ok') return;
      e.preventDefault();
      okBtn.disabled = true;
      try {
        const r = onOk ? await onOk(form) : true;
        resolve(r ?? true);
        dlg.close();
      } catch (x) {
        err.textContent = x.message;
      } finally {
        okBtn.disabled = false;
      }
    });
    dlg.addEventListener('close', () => { dlg.remove(); resolve(false); });
    document.body.append(dlg);
    dlg.showModal();
    form.querySelector('input, textarea, select')?.focus();
  });
}

// ----- index: all events -----
async function indexPage(url, key) {
  const page = newPage(url);
  page.refresh = route;
  adminKey = key;
  let data;
  try {
    data = await api(adminAPI('folders'));
  } catch (err) {
    return showError(page, err);
  }
  if (current !== page) return;
  const list = data.events;
  setShareBase(data.urls);

  setHeader([h('span', { class: 'brand' }, 'คลังรูป')], [
    h('a', { class: 'btn', href: adminURL('/trash'), 'data-link': '', title: 'ถังขยะ' }, '🗑', h('span', { class: 'label' }, 'ถังขยะ')),
    button('＋', 'งานใหม่', () => openMkdir(), 'primary'),
  ]);
  document.title = 'คลังรูป';

  const total = list.reduce((s, e) => s + e.count, 0);
  const els = [h('div', { class: 'head' },
    h('h1', {}, 'งานทั้งหมด'),
    h('p', { class: 'muted' }, `${num(list.length)} งาน · ${num(total)} รูป`),
    list.length > 0 && h('p', { class: 'muted small' }, 'แต่ละงานมีลิงก์สุ่มของตัวเอง คนที่ได้ลิงก์จะเห็นเฉพาะงานนั้น · กด "แก้ไข" เพื่อเปลี่ยนชื่อ จัดการรูป ตั้งรูปปก · ลากรูปมาวางบนการ์ดเพื่ออัปโหลด'),
    h('p', { class: 'warn small' }, 'หน้านี้คือหน้าจัดการ อย่าส่งลิงก์ของหน้านี้ให้คนอื่น'))];

  if (!list.length) {
    els.push(h('div', { class: 'empty' },
      h('p', {}, 'ยังไม่มีงาน'),
      h('p', {}, 'กด ', h('b', {}, 'งานใหม่'), ' หรือก๊อปโฟลเดอร์รูปใส่ ', h('code', {}, 'photos'), ' ในเครื่องเซิร์ฟเวอร์')));
  } else {
    els.push(h('section', { class: 'cards' }, list.map(eventCard)));
  }
  page.el.replaceChildren(...els);
}

function eventCard(e) {
  const link = eventURL(e.token);
  const meta = [e.count ? `${num(e.count)} รูป` : 'ยังไม่มีรูป', e.hidden ? `ซ่อน ${num(e.hidden)}` : null, dayRange(e.first, e.last)].filter(Boolean).join(' · ');
  const card = h('div', { class: 'card' },
    h('a', { class: 'cover', href: editURL(e.path), 'data-link': '' }, e.cover ? fadeImg(thumbSrc(e.cover)) : h('div', { class: 'nocover' }, 'ยังไม่มีรูป')),
    h('div', { class: 'card-body' },
      e.parent && h('div', { class: 'card-parent', title: e.parent }, e.parent.replaceAll('/', ' / ') + ' /'),
      h('a', { class: 'card-title', href: editURL(e.path), 'data-link': '', title: e.title }, e.title),
      e.title !== e.name && h('div', { class: 'card-folder', title: 'ชื่อโฟลเดอร์' }, '📁 ' + e.name),
      h('div', { class: 'muted card-meta' }, meta),
      h('div', { class: 'card-link', title: shareBase + link }, link),
      h('div', { class: 'card-actions' },
        h('a', { class: 'btn small primary', href: editURL(e.path), 'data-link': '' }, 'แก้ไข'),
        h('button', { class: 'btn small', onclick: () => copyLink(shareBase + link) }, 'คัดลอกลิงก์'),
        h('a', { class: 'btn small ghost', href: link, 'data-link': '' }, 'ดูหน้าปก'),
        h('button', { class: 'btn small ghost', onclick: () => pickFiles(e.path) }, 'อัปโหลด'))));

  // drop photos straight onto a card
  card.addEventListener('dragover', (ev) => {
    if (!hasFiles(ev)) return;
    ev.preventDefault();
    card.classList.add('drop');
  });
  card.addEventListener('dragleave', (ev) => { if (!card.contains(ev.relatedTarget)) card.classList.remove('drop'); });
  card.addEventListener('drop', (ev) => {
    if (!hasFiles(ev)) return;
    ev.preventDefault();
    card.classList.remove('drop');
    uploadFiles(e.path, ev.dataTransfer.files);
  });
  return card;
}

async function rotateLink(path, title) {
  const r = await ask({
    title: 'สุ่มลิงก์ใหม่?',
    body: [h('p', {}, 'งาน ', h('b', {}, title), ' จะได้ลิงก์ใหม่ และ', h('b', {}, 'ลิงก์เดิมจะเปิดไม่ได้อีก'), ' คนที่เคยได้ลิงก์เดิมไปต้องขอลิงก์ใหม่')],
    ok: 'สุ่มลิงก์ใหม่',
    onOk: () => api(adminAPI('rotate?path=' + encodeURIComponent(path)), { method: 'POST' }),
  });
  if (!r) return;
  await route();
  toast('สุ่มลิงก์ใหม่แล้ว ลิงก์เก่าเปิดไม่ได้แล้ว');
  copyLink(shareBase + eventURL(r.token), true);
}

async function copyLink(text, quiet) {
  let ok = false;
  try {
    await navigator.clipboard.writeText(text);
    ok = true;
  } catch {
    // http:// on a LAN address is not a "secure context", so the Clipboard API is missing
    const ta = h('textarea', { style: 'position:fixed;opacity:0' });
    ta.value = text;
    document.body.append(ta);
    ta.select();
    try { ok = document.execCommand('copy'); } catch {}
    ta.remove();
  }
  if (ok) return toast(quiet ? 'สุ่มลิงก์ใหม่และคัดลอกแล้ว · ลิงก์เก่าเปิดไม่ได้แล้ว' : 'คัดลอกลิงก์แล้ว');
  // still no luck: show the link selected so it can be copied by hand
  const input = $('linkInput');
  input.value = text;
  $('linkDialog').showModal();
  input.focus();
  input.select();
}

// ----- editor: one event -----
const dtFmt = new Intl.DateTimeFormat('th-TH', { day: 'numeric', month: 'short', year: '2-digit', hour: '2-digit', minute: '2-digit' });
const toLocalInput = (unix) => {
  const d = new Date(unix * 1000);
  const p = (n) => String(n).padStart(2, '0');
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())}T${p(d.getHours())}:${p(d.getMinutes())}`;
};

async function editPage(url, key, path) {
  const page = newPage(url);
  page.refresh = route;
  adminKey = key;
  let data, folders;
  try {
    [data, folders] = await Promise.all([api(adminAPI('event?path=' + encodeURIComponent(path))), api(adminAPI('folders'))]);
  } catch (err) {
    return showError(page, err);
  }
  if (current !== page) return;
  setShareBase(folders.urls);
  const ev = data.event;
  const link = shareBase + eventURL(data.token);
  const shownTitle = ev.title || ev.name;
  page.uploadPath = ev.path;
  document.title = 'แก้ไข · ' + shownTitle;
  setHeader([h('a', { class: 'back', href: adminURL(), 'data-link': '' }, '‹ งานทั้งหมด')], [
    h('a', { class: 'btn', href: eventURL(data.token), 'data-link': '' }, '👁', h('span', { class: 'label' }, 'ดูหน้าปก')),
    button('⧉', 'คัดลอกลิงก์', () => copyLink(link)),
    button('↑', 'อัปโหลด', () => pickFiles(ev.path), 'primary'),
  ]);

  // ---- event details ----
  const titleIn = h('input', { value: ev.title, placeholder: ev.name, maxlength: 200 });
  const descIn = h('textarea', { rows: 2, maxlength: 2000, placeholder: 'เช่น ขอบคุณทุกคนที่มาร่วมงาน' });
  descIn.value = ev.desc;
  const saveDetails = async () => {
    try {
      await post('event/update', { path: ev.path, title: titleIn.value, desc: descIn.value });
      toast('บันทึกแล้ว');
      route();
    } catch (err) { toast('บันทึกไม่สำเร็จ: ' + err.message); }
  };
  const details = h('section', { class: 'panel' },
    h('h2', {}, 'ข้อมูลงาน'),
    h('label', { class: 'field' }, h('span', {}, 'ชื่องานที่แสดง'), titleIn, h('small', { class: 'muted' }, 'ถ้าเว้นว่างจะใช้ชื่อโฟลเดอร์')),
    h('label', { class: 'field' }, h('span', {}, 'คำบรรยายใต้ชื่องาน'), descIn),
    h('div', { class: 'row-actions' }, h('button', { class: 'btn primary', onclick: saveDetails }, 'บันทึก')),
    h('div', { class: 'subtle-row' },
      h('span', { class: 'muted small' }, '📁 ', ev.path.replaceAll('/', ' / ')),
      h('button', { class: 'btn small ghost', onclick: () => renameEvent(ev) }, 'เปลี่ยนชื่อโฟลเดอร์'),
      h('button', { class: 'btn small ghost', onclick: () => rotateLink(ev.path, shownTitle) }, 'สุ่มลิงก์ใหม่'),
      h('button', { class: 'btn small danger-ghost', onclick: () => deleteEvent(ev, shownTitle) }, 'ลบงานนี้')));

  // ---- photos ----
  const photos = ev.photos;
  const selected = new Set();
  let last = -1;
  const count = h('span', { class: 'sel-count' });
  const tools = h('div', { class: 'tools' });
  const grid = h('div', { class: 'jrow egrid' });

  const names = () => [...selected];
  const act = async (action, body, msg) => {
    try {
      await post(action, { path: ev.path, names: names(), ...body });
      if (msg) toast(msg);
      route();
    } catch (err) { toast('ไม่สำเร็จ: ' + err.message); }
  };
  const tool = (label, fn, opts = {}) => h('button', { class: 'btn small ' + (opts.cls || ''), onclick: fn, disabled: opts.disabled }, label);

  const renderTools = () => {
    const n = selected.size;
    const sel = photos.filter((p) => selected.has(p.n));
    const anyHidden = sel.some((p) => p.hidden), anyShown = sel.some((p) => !p.hidden);
    count.textContent = n ? `เลือก ${num(n)} รูป` : `${num(photos.length)} รูป · กดที่รูปเพื่อเลือก (Shift = เลือกเป็นช่วง)`;
    tools.replaceChildren(...[
      count,
      tool(n === photos.length ? 'ยกเลิกเลือก' : 'เลือกทั้งหมด', () => {
        if (selected.size === photos.length) selected.clear(); else photos.forEach((p) => selected.add(p.n));
        refreshSel();
      }, { disabled: !photos.length }),
      n > 0 && h('span', { class: 'tool-sep' }),
      n > 0 && tool('↺ หมุนซ้าย', () => act('photos/rotate', { deg: -90 })),
      n > 0 && tool('↻ หมุนขวา', () => act('photos/rotate', { deg: 90 })),
      n === 1 && tool('★ ตั้งเป็นรูปปก', async () => {
        try { await post('event/update', { path: ev.path, cover: names()[0] }); toast('ตั้งรูปปกแล้ว'); route(); } catch (err) { toast(err.message); }
      }),
      n > 0 && anyShown && tool('ซ่อนจากคนดู', () => act('photos/hide', { hidden: true }, 'ซ่อนแล้ว คนที่ได้ลิงก์จะไม่เห็นรูปเหล่านี้')),
      n > 0 && anyHidden && tool('เลิกซ่อน', () => act('photos/hide', { hidden: false }, 'เลิกซ่อนแล้ว')),
      n > 0 && tool('🕓 แก้วันที่', () => editDates(ev, sel)),
      n > 0 && tool('ย้ายไปงานอื่น', () => movePhotos(ev, sel, folders.events)),
      n > 0 && tool('ลบ', () => deletePhotos(ev, sel), { cls: 'danger-ghost' }),
    ].filter(Boolean)); // replaceChildren would print `false` as text
  };
  const refreshSel = () => {
    for (const el of grid.children) el.classList.toggle('sel', selected.has(el.dataset.n));
    renderTools();
  };

  photos.forEach((p, i) => {
    const isCover = p.k === ev.cover;
    const tile = h('div', {
      class: 'et' + (p.hidden ? ' hid' : ''), 'data-n': p.n, title: `${p.n}\n${dtFmt.format(new Date(p.taken * 1000))}${p.fixed ? ' (แก้แล้ว)' : ''}`,
      style: `--ar:${(p.w / p.h).toFixed(4)}`,
      onclick: (e) => {
        if (e.shiftKey && last >= 0) {
          const [a, b] = [Math.min(last, i), Math.max(last, i)];
          for (let j = a; j <= b; j++) selected.add(photos[j].n);
        } else if (selected.has(p.n)) selected.delete(p.n);
        else selected.add(p.n);
        last = i;
        refreshSel();
      },
      ondblclick: () => openLightbox(photos, i),
    },
      gridImg(p, 150, 96),
      h('span', { class: 'check' }, '✓'),
      h('span', { class: 'badges' },
        isCover && h('b', { class: 'badge cover' }, '★ ปก'),
        p.hidden && h('b', { class: 'badge' }, 'ซ่อน'),
        p.fixed && h('b', { class: 'badge' }, 'แก้วันที่')));
    grid.append(tile);
  });
  renderTools();

  page.el.replaceChildren(
    h('div', { class: 'head' }, h('h1', {}, words(shownTitle)), h('p', { class: 'muted' }, `${num(photos.length)} รูป`)),
    details,
    h('section', { class: 'panel' },
      h('h2', {}, 'รูปในงาน'),
      h('div', { class: 'toolbar' }, tools),
      photos.length ? grid : h('div', { class: 'empty' }, h('p', {}, 'ยังไม่มีรูป'), h('p', {}, 'กด ', h('b', {}, 'อัปโหลด'), ' หรือลากรูปมาวางที่หน้านี้')),
      photos.length > 0 && h('p', { class: 'muted small' }, 'ดับเบิลคลิกที่รูปเพื่อดูรูปใหญ่ · การหมุน วันที่ และการซ่อน ไม่แก้ไฟล์ต้นฉบับ')));
}

async function renameEvent(ev) {
  const input = h('input', { value: ev.name, required: true, maxlength: 200 });
  const r = await ask({
    title: 'เปลี่ยนชื่อโฟลเดอร์',
    body: [h('p', { class: 'muted small' }, 'ลิงก์ที่แชร์ไปแล้วยังใช้ได้เหมือนเดิม'), input],
    ok: 'เปลี่ยนชื่อ',
    onOk: () => post('event/rename', { path: ev.path, name: input.value.trim() }),
  });
  if (r) {
    toast('เปลี่ยนชื่อแล้ว');
    history.replaceState(null, '', editURL(r.path));
    route();
  }
}

async function deleteEvent(ev, title) {
  const ok = await ask({
    title: 'ลบงานนี้?',
    body: [h('p', {}, 'งาน ', h('b', {}, title), ` และรูปทั้งหมด ${num(ev.photos.length)} รูป (รวมงานย่อยข้างใน) จะถูกย้ายไปถังขยะ`),
      h('p', {}, h('b', {}, 'ลิงก์ของงานนี้จะเปิดไม่ได้ทันที'), ' · กู้คืนได้จากหน้าถังขยะ (จะได้ลิงก์ใหม่)')],
    ok: 'ย้ายไปถังขยะ', danger: true,
    onOk: () => post('event/delete', { path: ev.path }),
  });
  if (ok) { toast('ย้ายงานไปถังขยะแล้ว'); navigate(adminURL()); }
}

async function deletePhotos(ev, sel) {
  const ok = await ask({
    title: `ลบ ${num(sel.length)} รูป?`,
    body: [h('p', {}, 'รูปจะถูกย้ายไปถังขยะ กู้คืนได้จากหน้าถังขยะ')],
    ok: 'ย้ายไปถังขยะ', danger: true,
    onOk: () => post('photos/delete', { path: ev.path, names: sel.map((p) => p.n) }),
  });
  if (ok) { toast('ย้ายไปถังขยะแล้ว'); route(); }
}

async function movePhotos(ev, sel, events) {
  const others = events.filter((e) => e.path !== ev.path);
  if (!others.length) return toast('ยังไม่มีงานอื่นให้ย้ายไป');
  const select = h('select', {}, others.map((e) => h('option', { value: e.path }, (e.parent ? e.parent.replaceAll('/', ' / ') + ' / ' : '') + e.title)));
  const ok = await ask({
    title: `ย้าย ${num(sel.length)} รูปไปงานอื่น`,
    body: [h('label', { class: 'field' }, h('span', {}, 'ย้ายไปที่'), select)],
    ok: 'ย้าย',
    onOk: () => post('photos/move', { path: ev.path, names: sel.map((p) => p.n), to: select.value }),
  });
  if (ok) { toast('ย้ายแล้ว'); route(); }
}

async function editDates(ev, sel) {
  const first = sel[0];
  const mode = (v, label, checked) => h('label', { class: 'radio' }, h('input', { type: 'radio', name: 'mode', value: v, checked }), label);
  const when = h('input', { type: 'datetime-local', value: toLocalInput(first.taken) });
  const hours = h('input', { type: 'number', value: 0, step: 1, style: 'width:90px' });
  const days = h('input', { type: 'number', value: 0, step: 1, style: 'width:90px' });
  const ok = await ask({
    title: `แก้วันที่ ${num(sel.length)} รูป`,
    body: [
      mode('set', 'ตั้งเป็นวันเวลานี้', true), h('div', { class: 'indent' }, when),
      mode('shift', 'เลื่อนเวลา (เช่น นาฬิกากล้องตั้งผิด)', false),
      h('div', { class: 'indent inline' }, days, ' วัน ', hours, ' ชั่วโมง ', h('small', { class: 'muted' }, '(ติดลบ = ถอยหลัง)')),
      mode('reset', 'ใช้วันที่เดิมจากไฟล์รูป', false),
    ],
    ok: 'บันทึก',
    onOk: (form) => {
      const m = form.querySelector('input[name=mode]:checked').value;
      if (m === 'set') {
        const t = Math.floor(new Date(when.value).getTime() / 1000);
        if (!t) throw new Error('กรุณาเลือกวันเวลา');
        return post('photos/date', { path: ev.path, names: sel.map((p) => p.n), taken: t });
      }
      if (m === 'shift') {
        const s = (+days.value || 0) * 86400 + (+hours.value || 0) * 3600;
        if (!s) throw new Error('กรุณาใส่จำนวนวันหรือชั่วโมง');
        return post('photos/date', { path: ev.path, names: sel.map((p) => p.n), shift: s });
      }
      return post('photos/date', { path: ev.path, names: sel.map((p) => p.n), reset: true });
    },
  });
  if (ok) { toast('แก้วันที่แล้ว'); route(); }
}

// ----- trash -----
async function trashPage(url, key) {
  const page = newPage(url);
  adminKey = key;
  let items;
  try {
    items = await api(adminAPI('trash'));
  } catch (err) {
    return showError(page, err);
  }
  if (current !== page) return;
  document.title = 'ถังขยะ';
  setHeader([h('a', { class: 'back', href: adminURL(), 'data-link': '' }, '‹ งานทั้งหมด')],
    items.length ? [button('✕', 'ล้างถังขยะ', () => purge('', `ทุกอย่างในถังขยะ (${num(items.length)} รายการ)`), 'danger')] : []);

  const whenFmt = new Intl.DateTimeFormat('th-TH', { dateStyle: 'medium', timeStyle: 'short' });
  const restore = async (it) => {
    try {
      const r = await post('trash/restore', { id: it.id });
      toast(it.kind === 'event' ? 'กู้คืนงานแล้ว (ได้ลิงก์ใหม่)' : 'กู้คืนรูปแล้ว');
      if (it.kind === 'event') navigate(editURL(r.path)); else route();
    } catch (err) { toast('กู้คืนไม่สำเร็จ: ' + err.message); }
  };
  const purge = async (id, what) => {
    const ok = await ask({
      title: 'ลบถาวร?', body: [h('p', {}, what, ' จะถูกลบออกจากเครื่องถาวร ', h('b', {}, 'กู้คืนไม่ได้อีก'))],
      ok: 'ลบถาวร', danger: true, onOk: () => post('trash/purge', { id }),
    });
    if (ok) { toast('ลบถาวรแล้ว'); route(); }
  };

  page.el.replaceChildren(
    h('div', { class: 'head' }, h('h1', {}, 'ถังขยะ'), h('p', { class: 'muted' }, 'รูปและงานที่ลบจะอยู่ที่นี่จนกว่าจะกดลบถาวร (ไฟล์อยู่ในโฟลเดอร์ photos\\.trash)')),
    items.length
      ? h('section', { class: 'panel trash' }, items.map((it) => h('div', { class: 'trash-item' },
          h('div', { class: 'trash-text' },
            h('b', {}, it.kind === 'event' ? `งาน "${it.title}"` : `${num(it.files)} รูปจากงาน "${it.title}"`),
            h('div', { class: 'muted small' }, `ลบเมื่อ ${whenFmt.format(new Date(it.when * 1000))}`, it.kind === 'event' ? ` · ${num(it.files)} รูป` : '', ` · เดิมอยู่ที่ ${it.path.replaceAll('/', ' / ')}`)),
          h('div', { class: 'row-actions' },
            h('button', { class: 'btn small primary', onclick: () => restore(it) }, 'กู้คืน'),
            h('button', { class: 'btn small danger-ghost', onclick: () => purge(it.id, it.kind === 'event' ? `งาน "${it.title}"` : `${num(it.files)} รูป`) }, 'ลบถาวร')))))
      : h('div', { class: 'empty' }, h('p', {}, 'ถังขยะว่าง')));
}

// ---------- event page: full-screen cover with a moving, tilted photo wall ----------
async function eventPage(url, token) {
  const page = newPage(url);
  let info;
  try {
    info = await api('/api/s/' + token);
  } catch (err) {
    return showError(page, err);
  }
  if (current !== page) return;

  setHeader();
  document.title = info.name;
  document.body.classList.add('on-hero');

  const wall = info.count ? new PhotoWall(token, (k) => timelineURL(token, k)) : null;
  const range = dayRange(info.first, info.last);
  const front = h('div', { class: 'front' },
    h('div', { class: 'front-inner' },
      range && h('div', { class: 'eyebrow' }, range),
      h('h1', { class: 'hero-title' }, words(info.name)),
      info.desc && h('p', { class: 'hero-desc' }, info.desc),
      h('p', { class: 'hero-meta' }, info.count ? `${num(info.count)} รูป` : 'ยังไม่มีรูปในงานนี้'),
      info.count > 0 && h('div', { class: 'cta' }, h('a', { class: 'btn primary big', href: timelineURL(token), 'data-link': '' }, 'ดูรูปทั้งหมด →'))));

  page.el.replaceChildren(h('section', { class: 'hero' }, wall?.el, h('div', { class: 'shade' }), front));
  wall?.start();
  page.unmount = () => wall?.stop();
}

// ---------- cover wall ----------
// How much motion this device can afford:
//   full  – CSS animation on the compositor, 3D tilt (devices with a real GPU)
//   lite  – same look drawn into a half-resolution canvas at 24fps (no GPU, weak CPU)
//   still – tilted wall that doesn't drift; photos still fade in and out
//           (reduced-motion setting, data saver)
// ?motion=full|lite|still in the URL forces a mode (for testing).
function motionTier() {
  const forced = new URLSearchParams(location.search).get('motion');
  if (['full', 'lite', 'still'].includes(forced)) return forced;
  if (matchMedia('(prefers-reduced-motion: reduce)').matches || navigator.connection?.saveData) return 'still';
  const weak = (navigator.deviceMemory && navigator.deviceMemory <= 2) || (navigator.hardwareConcurrency && navigator.hardwareConcurrency <= 2);
  return weak || softwareRendering() ? 'lite' : 'full';
}

// Chrome/Edge without a usable GPU render through SwiftShader / WARP / llvmpipe.
function softwareRendering() {
  try {
    const gl = document.createElement('canvas').getContext('webgl', { failIfMajorPerformanceCaveat: true });
    if (!gl) return true; // the browser itself says graphics would be slow
    const info = gl.getExtension('WEBGL_debug_renderer_info');
    const renderer = info ? gl.getParameter(info.UNMASKED_RENDERER_WEBGL) : '';
    gl.getExtension('WEBGL_lose_context')?.loseContext();
    return /swiftshader|llvmpipe|softpipe|basic render|microsoft basic|software/i.test(renderer);
  } catch {
    return true;
  }
}

const TIERS = {
  // rowFrac: row height as share of screen height; spread / depth: plane width / height vs screen
  full: { rowFrac: 0.24, rowMin: 130, rowMax: 300, spread: 2.2, depth: 2, maxRows: 10, swapMs: 2200 },
  lite: { rowFrac: 0.3, rowMin: 140, rowMax: 320, spread: 2.0, depth: 2.7, maxRows: 10, swapMs: 3000, fps: 24 },
  still: { rowFrac: 0.3, rowMin: 140, rowMax: 320, spread: 2.0, depth: 2.7, maxRows: 10, swapMs: 4000 },
};
const WALL_UNIQUE = 48; // distinct photos on the wall at any moment

// PhotoWall: rows of random photos on a tilted 3D plane, drifting left and
// right alternately. Only WALL_UNIQUE distinct photos are on screen at once
// (each repeated a few times); every few seconds one of them is replaced
// everywhere by a fresh one, so memory and data stay flat however long it runs.
class PhotoWall {
  constructor(token, linkFor) {
    this.token = token;
    this.linkFor = linkFor;
    this.tier = motionTier();
    this.shown = [];   // photos currently on the wall
    this.reserve = []; // fetched, not yet shown
    this.seed = randomSeed();
    this.nextPage = 0;
    this.stopped = false;
    this.plane = h('div', { class: 'plane' });
    this.el = h('div', { class: 'stage', 'aria-hidden': 'true' }, this.plane);
    this.onVisibility = () => this.el.classList.toggle('paused', document.hidden);
  }

  async fetchPage(n) {
    const r = await api(`/api/s/${this.token}/feed?seed=${this.seed}&page=${this.nextPage}&n=${n}`);
    if (r.done) { this.seed = randomSeed(); this.nextPage = 0; } else this.nextPage++;
    return r.photos;
  }

  async start() {
    try {
      // The first page is exactly the wall's photos; later pages only refill the reserve.
      this.shown = await this.fetchPage(WALL_UNIQUE);
    } catch (err) {
      toast('โหลดรูปไม่สำเร็จ: ' + err.message);
      return;
    }
    if (!this.shown.length || this.stopped) return;
    document.addEventListener('visibilitychange', this.onVisibility);
    this.build();
    if (this.tier === 'full') this.watchFrameRate();
  }

  stop() {
    this.stopped = true;
    clearInterval(this.timer);
    cancelAnimationFrame(this.raf);
    document.removeEventListener('visibilitychange', this.onVisibility);
  }

  build() {
    clearInterval(this.timer);
    cancelAnimationFrame(this.raf);
    const cfg = TIERS[this.tier];
    const vw = innerWidth, vh = innerHeight;
    const rowH = Math.round(Math.min(cfg.rowMax, Math.max(cfg.rowMin, vh * cfg.rowFrac)));
    const gap = Math.round(rowH * 0.08);
    // The plane is tilted and seen in perspective, so it must be bigger than
    // the screen to cover every corner.
    const planeW = Math.round(Math.max(vw, vh) * cfg.spread);
    const rows = Math.min(cfg.maxRows, Math.max(4, Math.ceil((vh * cfg.depth) / (rowH + gap))));
    this.geo = { rowH, gap, planeW };
    this.el.className = 'stage ' + this.tier + (document.hidden ? ' paused' : '');
    this.plane.replaceChildren();
    this.canvas?.remove();
    this.canvas = null;

    // Each row: one "half" of tiles wide enough to cover the plane. It is shown
    // twice in a row so moving by exactly one half loops seamlessly.
    // Tiles refer to slots in this.shown, so a swap updates every copy.
    this.rows = [];
    let next = 0;
    for (let r = 0; r < rows; r++) {
      const items = [];
      let width = 0;
      while (width < planeW || items.length < 3) {
        const i = next++ % this.shown.length;
        const p = this.shown[i];
        const w = Math.round((p.w / p.h) * rowH);
        items.push({ i, w });
        width += w + gap;
        if (items.length > 60) break;
      }
      const speed = 22 + ((r * 7) % 4) * 6; // px per second, slightly different per row
      this.rows.push({ items, half: width, speed, dir: r % 2 ? 1 : -1, off: Math.random() * width });
    }

    if (this.tier === 'lite') this.buildCanvas();
    else this.buildDOM();
    this.timer = setInterval(() => this.swapOne(), cfg.swapMs);
  }

  // full / still: real DOM tiles on a CSS 3D plane (crisp, clickable)
  buildDOM() {
    const { rowH, gap, planeW } = this.geo;
    this.plane.style.width = planeW + 'px';
    this.plane.style.setProperty('--rowh', rowH + 'px');
    this.plane.style.setProperty('--gap', gap + 'px');
    for (const row of this.rows) {
      const tiles = [...row.items, ...row.items].map((it) => this.tile(this.shown[it.i], it.w));
      const track = h('div', { class: 'track' }, tiles);
      if (this.tier === 'full') {
        const dur = row.half / row.speed;
        track.style.animationDuration = dur + 's';
        track.style.animationDelay = -Math.random() * dur + 's';
      } else {
        track.style.transform = `translate3d(${(row.dir < 0 ? -row.off : row.off - row.half).toFixed(1)}px,0,0)`;
      }
      this.plane.append(h('div', { class: 'wall-row' + (row.dir > 0 ? ' rev' : '') }, track));
    }
  }

  tile(p, w) {
    const img = fadeImg(wallSrc(p.k));
    img.loading = 'eager';
    return h('a', { class: 'wtile', 'data-k': p.k, href: this.linkFor(p.k), 'data-link': '', tabindex: '-1', style: `width:${w}px` }, img);
  }

  // lite: without a GPU the browser re-composites the big tilted DOM layers on
  // the CPU every frame (measured ~1.5 cores). Drawing the same wall into a
  // half-resolution canvas costs a fraction of that; the dark shade on top
  // hides the softer image.
  buildCanvas() {
    const scale = 0.5;
    const cv = (this.canvas = h('canvas', { class: 'wall-canvas' }));
    cv.width = Math.max(1, Math.round(innerWidth * scale));
    cv.height = Math.max(1, Math.round(innerHeight * scale));
    this.el.append(cv);
    this.ctx = cv.getContext('2d', { alpha: false });
    this.slots = this.shown.map((p) => this.loadSlot(p));
    const fps = TIERS.lite.fps;
    let last = performance.now();
    let slow = 0, frames = 0;
    const tick = (now) => {
      if (this.stopped || this.canvas !== cv) return;
      this.raf = requestAnimationFrame(tick);
      if (document.hidden) { last = now; return; }
      const dt = now - last;
      if (dt < 1000 / fps - 4) return;
      last = now;
      // if even this can't keep up (several frames in a row under ~8fps), stop moving
      slow = dt > 120 ? slow + 1 : 0;
      if (++frames > 20 && slow > 4) return this.downgrade('still');
      for (const row of this.rows) row.off = (row.off + row.speed * Math.min(dt, 200) / 1000) % row.half;
      this.drawCanvas(now);
    };
    this.raf = requestAnimationFrame(tick);
  }

  loadSlot(p, before) {
    const s = { p, img: new Image(), ready: false, prev: before?.ready ? before.img : null, t0: 0 };
    s.img.onload = () => { s.ready = true; s.t0 = performance.now(); };
    s.img.src = wallSrc(p.k);
    return s;
  }

  drawCanvas(now) {
    const { rowH, gap, planeW } = this.geo;
    const ctx = this.ctx, cv = this.canvas;
    const scale = cv.width / innerWidth;
    // same look as the CSS plane: rotateX(38deg) seen from 1100px, pushed back 260px, turned -14deg
    const tilt = (38 * Math.PI) / 180, cosT = Math.cos(tilt), sinT = Math.sin(tilt);
    const persp = 1100, push = 260, turn = (-14 * Math.PI) / 180;
    ctx.setTransform(1, 0, 0, 1, 0, 0);
    ctx.fillStyle = '#08080a';
    ctx.fillRect(0, 0, cv.width, cv.height);
    const n = this.rows.length;
    this.rows.forEach((row, r) => {
      const y = (r - (n - 1) / 2) * (rowH + gap); // row centre on the plane
      const s = persp / (persp + push - y * sinT); // farther rows (top) are smaller
      ctx.setTransform(1, 0, 0, 1, 0, 0);
      ctx.translate(cv.width / 2, cv.height / 2);
      ctx.rotate(turn);
      ctx.scale(scale * s, scale * s);
      ctx.translate(0, y * cosT);
      ctx.scale(1, cosT); // tilted rows look shorter
      // far rows are scaled down, so draw them longer to still reach the corners;
      // anything outside the canvas is clipped for free
      const reach = planeW / 2 / s;
      let x = -planeW / 2 - (row.dir < 0 ? row.off : row.half - row.off);
      while (x > -reach) x -= row.half; // step back whole halves to keep the pattern aligned
      for (let k = 0; x < reach; k++) {
        const it = row.items[k % row.items.length];
        if (x + it.w > -reach) this.drawSlot(this.slots[it.i], x, -rowH / 2, it.w, rowH, now);
        x += it.w + gap;
      }
    });
  }

  drawSlot(s, x, y, w, h, now) {
    const ctx = this.ctx;
    const a = s.ready ? Math.min(1, (now - s.t0) / 700) : 0;
    if (a < 1) {
      if (s.prev) cover(ctx, s.prev, x, y, w, h);
      else { ctx.fillStyle = '#1c1c22'; ctx.fillRect(x, y, w, h); }
    }
    if (a > 0) {
      ctx.globalAlpha = a;
      cover(ctx, s.img, x, y, w, h);
      ctx.globalAlpha = 1;
    }
    if (a >= 1) s.prev = null;
  }

  // full mode: if the device turns out not to keep up, switch to lite.
  // Two slow 2-second samples in a row are needed, so a passing hiccup
  // (another app, images still decoding) doesn't downgrade a capable device.
  watchFrameRate() {
    const sample = () => new Promise((resolve) => {
      let frames = 0;
      const t0 = performance.now();
      const count = (now) => {
        if (this.stopped) return resolve(Infinity);
        frames++;
        if (now - t0 < 2000) return requestAnimationFrame(count);
        resolve(document.hidden ? Infinity : frames / ((now - t0) / 1000));
      };
      requestAnimationFrame(count);
    });
    setTimeout(async () => {
      if (this.stopped || document.hidden) return;
      if ((await sample()) < 40 && (await sample()) < 40) this.downgrade('lite');
    }, 2500); // let the first images decode before judging
  }

  downgrade(tier) {
    if (this.stopped || this.tier === tier) return;
    this.tier = tier;
    this.build();
  }

  async swapOne() {
    if (document.hidden || this.stopped) return;
    if (this.reserve.length < 2 && !this.refilling) {
      this.refilling = true;
      try {
        const onWall = new Set(this.shown.map((p) => p.k));
        this.reserve.push(...(await this.fetchPage(12)).filter((p) => !onWall.has(p.k)));
      } catch {} finally { this.refilling = false; }
    }
    const next = this.reserve.shift();
    if (!next || this.stopped) return; // event has no more photos than the wall shows
    // Replace one photo everywhere it appears, so the number of distinct
    // images (and decoded memory) on the wall never grows.
    const i = Math.floor(Math.random() * this.shown.length);
    const old = this.shown[i];
    this.shown[i] = next;
    if (this.canvas) {
      this.slots[i] = this.loadSlot(next, this.slots[i]);
      return;
    }
    const tiles = [...this.plane.querySelectorAll(`.wtile[data-k="${old.k}"]`)];
    const pre = new Image();
    pre.onload = () => {
      tiles.forEach((x) => x.querySelector('img').classList.remove('in'));
      setTimeout(() => {
        for (const x of tiles) {
          x.dataset.k = next.k;
          x.setAttribute('href', this.linkFor(next.k));
          const img = x.querySelector('img');
          img.src = pre.src;
          img.classList.add('in');
        }
      }, 700);
    };
    pre.src = wallSrc(next.k);
  }
}

// draw img into the box, cropped to fill it (like object-fit: cover)
function cover(ctx, img, x, y, w, h) {
  const iw = img.naturalWidth, ih = img.naturalHeight;
  if (!iw || !ih) return;
  let sx = 0, sy = 0, sw = iw, sh = ih;
  if (iw / ih > w / h) { sw = ih * (w / h); sx = (iw - sw) / 2; } else { sh = iw * (h / w); sy = (ih - sh) / 2; }
  ctx.drawImage(img, sx, sy, sw, sh, x, y, w, h);
}

// ---------- timeline page ----------
async function timelinePage(url, token, focusKey) {
  const page = newPage(url);
  let t;
  try {
    t = await api('/api/s/' + token + '/timeline');
  } catch (err) {
    return showError(page, err);
  }
  if (current !== page) return;

  setHeader([h('a', { class: 'back', href: eventURL(token), 'data-link': '' }, '‹ ', t.name)]);
  document.title = t.name + ' · รูปทั้งหมด';

  const all = t.days.flatMap((d) => d.photos);
  const index = new Map(all.map((p, i) => [p.k, i]));
  const els = [h('div', { class: 'head' }, h('h1', {}, words(t.name)), h('p', { class: 'muted' }, `${num(t.days.length)} วัน · ${num(all.length)} รูป`))];

  if (!all.length) {
    els.push(h('div', { class: 'empty' }, h('p', {}, 'ยังไม่มีรูปในงานนี้')));
  } else {
    if (t.days.length > 1) {
      els.push(h('nav', { class: 'days-nav' }, t.days.map((d) =>
        h('button', { onclick: () => document.getElementById('d-' + d.day)?.scrollIntoView({ behavior: 'smooth' }) }, `${shortDayFmt.format(parseDay(d.day))} (${d.photos.length})`))));
    }
    for (const d of t.days) {
      els.push(h('section', { class: 'day', id: 'd-' + d.day },
        h('h2', { class: 'day-head' }, fmtDay(d.day), h('span', { class: 'muted' }, `${num(d.photos.length)} รูป`)),
        h('div', { class: 'jrow' }, d.photos.map((p) =>
          h('a', {
            class: 'jt', href: largeSrc(p.k), 'data-key': p.k, title: p.n, style: `--ar:${(p.w / p.h).toFixed(4)}`,
            onclick: (e) => { if (e.button || e.ctrlKey || e.metaKey) return; e.preventDefault(); openLightbox(all, index.get(p.k)); },
          }, gridImg(p, 220, 130))))));
    }
  }
  page.el.replaceChildren(...els);

  if (focusKey) {
    const el = page.el.querySelector(`[data-key="${CSS.escape(focusKey)}"]`);
    if (el) {
      el.classList.add('focus');
      requestAnimationFrame(() => el.scrollIntoView({ block: 'center' }));
    }
  }
}

// ---------- lightbox ----------
const lb = { list: [], i: 0, open: false };
const lbImg = $('lbImg');

function openLightbox(list, i) {
  lb.list = list;
  lb.i = i;
  lb.open = true;
  $('lightbox').hidden = false;
  document.body.classList.add('noscroll');
  showLightbox();
}

function closeLightbox() {
  if (!lb.open) return;
  lb.open = false;
  $('lightbox').hidden = true;
  document.body.classList.remove('noscroll');
  lbImg.removeAttribute('src');
  // keep the timeline scrolled to the photo you were last looking at
  const p = lb.list[lb.i];
  const el = p && app.querySelector(`[data-key="${CSS.escape(p.k)}"]`);
  if (el) {
    app.querySelectorAll('.jt.focus').forEach((x) => x.classList.remove('focus'));
    el.classList.add('focus');
    const r = el.getBoundingClientRect();
    if (r.bottom < 60 || r.top > innerHeight) el.scrollIntoView({ block: 'center' });
  }
}

function showLightbox() {
  const p = lb.list[lb.i];
  if (!p) return;
  lbImg.src = thumbSrc(p.k); // already cached: shows instantly, then swaps to the sharp one
  const big = new Image();
  big.onload = () => { if (lb.open && lb.list[lb.i] === p) lbImg.src = big.src; };
  big.src = largeSrc(p.k);
  for (const j of [lb.i + 1, lb.i - 1]) if (lb.list[j]) new Image().src = largeSrc(lb.list[j].k);
  $('lbInfo').textContent = `${fmtDay(p.d)} · ${p.n} · ${num(lb.i + 1)}/${num(lb.list.length)}`;
  $('lbDownload').href = origSrc(p.k) + '?dl=1';
  $('lbPrev').style.visibility = lb.i > 0 ? '' : 'hidden';
  $('lbNext').style.visibility = lb.i < lb.list.length - 1 ? '' : 'hidden';
}

function step(d) {
  const j = lb.i + d;
  if (j < 0 || j >= lb.list.length) return;
  lb.i = j;
  showLightbox();
}

$('lbClose').onclick = closeLightbox;
$('lbPrev').onclick = () => step(-1);
$('lbNext').onclick = () => step(1);
$('lightbox').addEventListener('click', (e) => { if (e.target.id === 'lightbox') closeLightbox(); });
addEventListener('keydown', (e) => {
  if (!lb.open) return;
  if (e.key === 'Escape') closeLightbox();
  else if (e.key === 'ArrowLeft') step(-1);
  else if (e.key === 'ArrowRight') step(1);
});
let touchX = null;
$('lightbox').addEventListener('touchstart', (e) => { touchX = e.touches[0].clientX; }, { passive: true });
$('lightbox').addEventListener('touchend', (e) => {
  if (touchX == null) return;
  const dx = e.changedTouches[0].clientX - touchX;
  touchX = null;
  if (Math.abs(dx) > 50) step(dx < 0 ? 1 : -1);
});

// ---------- upload (owner pages) ----------
const SUPPORTED = /\.(jpe?g|png|gif|webp|heic|heif)$/i;
const hasFiles = (e) => [...(e.dataTransfer?.types || [])].includes('Files');
let uploadTarget = '';
let uploading = false;

// stop the browser from opening a photo dropped outside a card
addEventListener('dragover', (e) => { if (hasFiles(e)) e.preventDefault(); });
addEventListener('drop', (e) => {
  if (!hasFiles(e)) return;
  const handled = e.defaultPrevented; // a card on the index page already took it
  e.preventDefault();
  if (!handled && current?.uploadPath) uploadFiles(current.uploadPath, e.dataTransfer.files); // editor page
});

function pickFiles(path) {
  uploadTarget = path;
  $('fileInput').value = '';
  $('fileInput').click();
}
$('fileInput').addEventListener('change', (e) => uploadFiles(uploadTarget, e.target.files));

function sendBatch(path, files, onProgress) {
  return new Promise((resolve, reject) => {
    const fd = new FormData();
    for (const f of files) fd.append('files', f, f.name);
    const xhr = new XMLHttpRequest();
    xhr.open('POST', adminAPI('upload?path=' + encodeURIComponent(path)));
    xhr.upload.onprogress = (e) => onProgress(e.loaded);
    xhr.onload = () => (xhr.status < 300 ? resolve(JSON.parse(xhr.responseText)) : reject(new Error(xhr.responseText || xhr.statusText)));
    xhr.onerror = () => reject(new Error('เชื่อมต่อเซิร์ฟเวอร์ไม่ได้'));
    xhr.send(fd);
  });
}

async function uploadFiles(path, fileList) {
  if (uploading) return toast('กำลังอัปโหลดชุดก่อนหน้าอยู่');
  const files = [...fileList].filter((f) => SUPPORTED.test(f.name));
  const rejected = fileList.length - files.length;
  if (!files.length) return toast('ไม่มีไฟล์ที่รองรับ (jpg, png, gif, webp, heic)');

  // send in batches of ~100MB so one huge request can't fail everything
  const batches = [];
  let cur = [], size = 0;
  for (const f of files) {
    if (cur.length && (size + f.size > 100e6 || cur.length >= 50)) { batches.push(cur); cur = []; size = 0; }
    cur.push(f); size += f.size;
  }
  batches.push(cur);

  const total = files.reduce((s, f) => s + f.size, 0) || 1;
  let sent = 0, saved = 0;
  uploading = true;
  try {
    for (const b of batches) {
      const bytes = b.reduce((s, f) => s + f.size, 0);
      const r = await sendBatch(path, b, (loaded) => toast(`กำลังอัปโหลด ${num(files.length)} รูป…`, (sent + loaded) / total));
      sent += bytes;
      saved += r.saved;
    }
    toast(`อัปโหลดแล้ว ${num(saved)} รูป` + (rejected ? ` (ข้าม ${num(rejected)} ไฟล์ที่ไม่รองรับ)` : ''));
    current?.refresh?.();
  } catch (err) {
    toast('อัปโหลดไม่สำเร็จ: ' + err.message);
  } finally {
    uploading = false;
  }
}

// ---------- new event ----------
function openMkdir() {
  $('mkdirName').value = '';
  $('mkdirError').textContent = '';
  $('mkdirDialog').showModal();
  $('mkdirName').focus();
}
$('mkdirForm').addEventListener('submit', async (e) => {
  if (e.submitter?.value !== 'ok') return;
  e.preventDefault();
  try {
    await api(adminAPI('mkdir'), {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ parent: '', name: $('mkdirName').value.trim() }),
    });
    $('mkdirDialog').close();
    route();
  } catch (err) {
    $('mkdirError').textContent = err.message;
  }
});

route();
