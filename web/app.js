'use strict';

// Pages:
//   /admin/<key>       owner's page: every event, copy / re-randomize links, upload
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
  else if (kind === 'admin' && id) indexPage(url, id);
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

// ---------- owner's index ----------
let shareBase = location.origin;
let adminKey = '';
const adminAPI = (p) => `/api/admin/${adminKey}/${p}`;

async function indexPage(url, key) {
  const page = newPage(url);
  page.isIndex = true;
  adminKey = key;
  let data;
  try {
    data = await api(adminAPI('folders'));
  } catch (err) {
    return showError(page, err);
  }
  if (current !== page) return;
  const list = data.events;

  // Share links must work on other devices, so never hand out "localhost".
  const local = ['localhost', '127.0.0.1', '[::1]'].includes(location.hostname);
  shareBase = local && data.urls?.length ? data.urls[0] : location.origin;

  setHeader([h('span', { class: 'brand' }, 'คลังรูป')], [button('＋', 'งานใหม่', () => openMkdir(), 'primary')]);
  document.title = 'คลังรูป';

  const total = list.reduce((s, e) => s + e.count, 0);
  const els = [h('div', { class: 'head' },
    h('h1', {}, 'งานทั้งหมด'),
    h('p', { class: 'muted' }, `${num(list.length)} งาน · ${num(total)} รูป`),
    list.length > 0 && h('p', { class: 'muted small' }, 'แต่ละงานมีลิงก์สุ่มของตัวเอง คนที่ได้ลิงก์จะเห็นเฉพาะงานนั้น · กด "สุ่มลิงก์ใหม่" แล้วลิงก์เก่าจะเปิดไม่ได้ทันที · ลากรูปมาวางบนการ์ดเพื่ออัปโหลด'),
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
  const meta = [e.count ? `${num(e.count)} รูป` : 'ยังไม่มีรูป', dayRange(e.first, e.last)].filter(Boolean).join(' · ');
  const card = h('div', { class: 'card' },
    h('a', { class: 'cover', href: link, 'data-link': '' }, e.cover ? fadeImg(thumbSrc(e.cover)) : h('div', { class: 'nocover' }, 'ยังไม่มีรูป')),
    h('div', { class: 'card-body' },
      e.parent && h('div', { class: 'card-parent', title: e.parent }, e.parent.replaceAll('/', ' / ') + ' /'),
      h('a', { class: 'card-title', href: link, 'data-link': '', title: e.name }, e.name),
      h('div', { class: 'muted card-meta' }, meta),
      h('div', { class: 'card-link', title: shareBase + link }, link),
      h('div', { class: 'card-actions' },
        h('button', { class: 'btn small', onclick: () => copyLink(shareBase + link) }, 'คัดลอกลิงก์'),
        h('button', { class: 'btn small ghost', onclick: () => rotateLink(e) }, 'สุ่มลิงก์ใหม่'),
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

function rotateLink(e) {
  $('rotateName').textContent = e.name;
  $('rotateDialog').returnValue = '';
  $('rotateDialog').showModal();
  $('rotateDialog').onclose = async () => {
    if ($('rotateDialog').returnValue !== 'ok') return;
    try {
      const r = await api(adminAPI('rotate?path=' + encodeURIComponent(e.path)), { method: 'POST' });
      await route();
      toast('สุ่มลิงก์ใหม่แล้ว ลิงก์เก่าเปิดไม่ได้แล้ว');
      copyLink(shareBase + eventURL(r.token), true);
    } catch (err) {
      toast('เปลี่ยนลิงก์ไม่สำเร็จ: ' + err.message);
    }
  };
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
      h('p', { class: 'hero-meta' }, info.count ? `${num(info.count)} รูป` : 'ยังไม่มีรูปในงานนี้'),
      info.count > 0 && h('div', { class: 'cta' }, h('a', { class: 'btn primary big', href: timelineURL(token), 'data-link': '' }, 'ดูรูปทั้งหมด →'))));

  page.el.replaceChildren(h('section', { class: 'hero' }, wall?.el, h('div', { class: 'shade' }), front));
  wall?.start();
  page.unmount = () => wall?.stop();
}

// PhotoWall: several rows of random photos on a tilted 3D plane. Rows drift
// left and right alternately forever; every few seconds one photo is swapped
// for another random one so the wall keeps changing.
class PhotoWall {
  constructor(token, linkFor) {
    this.token = token;
    this.linkFor = linkFor;
    this.pool = [];
    this.timer = null;
    this.stopped = false;
    this.plane = h('div', { class: 'plane' });
    this.el = h('div', { class: 'stage', 'aria-hidden': 'true' }, this.plane);
  }

  async start() {
    const seed = randomSeed();
    for (let page = 0; page < 3; page++) {
      try {
        const r = await api(`/api/s/${this.token}/feed?seed=${seed}&page=${page}&n=200`);
        this.pool.push(...r.photos);
        if (r.done) break;
      } catch (err) {
        toast('โหลดรูปไม่สำเร็จ: ' + err.message);
        return;
      }
    }
    if (!this.pool.length || this.stopped) return;
    this.build();
    this.timer = setInterval(() => this.swapOne(), 2200);
  }

  stop() {
    this.stopped = true;
    clearInterval(this.timer);
  }

  build() {
    const vw = innerWidth, vh = innerHeight;
    const rowH = Math.round(Math.min(300, Math.max(130, vh * 0.24)));
    const gap = Math.round(rowH * 0.08);
    // The plane is tilted and seen in perspective, so it must be much bigger
    // than the screen to cover every corner.
    const planeW = Math.max(vw, vh) * 2.2;
    const rows = Math.min(10, Math.max(4, Math.ceil((vh * 2) / (rowH + gap))));
    this.plane.style.width = planeW + 'px';
    this.plane.style.setProperty('--rowh', rowH + 'px');
    this.plane.style.setProperty('--gap', gap + 'px');

    let next = 0;
    const take = () => this.pool[next++ % this.pool.length];
    for (let r = 0; r < rows; r++) {
      // Fill one half of the track until it is wider than the plane, then
      // repeat it so translating by -50% loops seamlessly.
      const half = [];
      let width = 0;
      while (width < planeW || half.length < 3) {
        const p = take();
        half.push(p);
        width += (p.w / p.h) * rowH + gap;
        if (half.length > 60) break;
      }
      const track = h('div', { class: 'track' }, [...half, ...half].map((p) => this.tile(p, rowH)));
      const speed = 22 + ((r * 7) % 4) * 6; // px per second, slightly different per row
      track.style.animationDuration = width / speed + 's';
      track.style.animationDelay = -Math.random() * (width / speed) + 's';
      this.plane.append(h('div', { class: 'wall-row' + (r % 2 ? ' rev' : '') }, track));
    }
  }

  tile(p, rowH) {
    const img = fadeImg(thumbSrc(p.k));
    img.loading = 'eager';
    return h('a', { class: 'wtile', 'data-k': p.k, href: this.linkFor(p.k), 'data-link': '', tabindex: '-1', style: `width:${Math.round((p.w / p.h) * rowH)}px` }, img);
  }

  swapOne() {
    if (document.hidden || this.pool.length < 8) return;
    const tiles = this.plane.querySelectorAll('.wtile');
    const t = tiles[Math.floor(Math.random() * tiles.length)];
    const shownNow = new Set([...tiles].map((x) => x.dataset.k));
    let p;
    for (let i = 0; i < 10; i++) {
      p = this.pool[Math.floor(Math.random() * this.pool.length)];
      if (!shownNow.has(p.k)) break;
    }
    // Each track is two identical halves; change the tile and its twin together
    // so the loop seam stays invisible. Widths stay fixed (the new photo is cropped).
    const kids = [...t.parentElement.children];
    const i = kids.indexOf(t), n = kids.length / 2;
    const pair = [t, kids[i < n ? i + n : i - n]];
    const pre = new Image();
    pre.onload = () => {
      pair.forEach((x) => x.querySelector('img').classList.remove('in'));
      setTimeout(() => {
        for (const x of pair) {
          x.dataset.k = p.k;
          x.setAttribute('href', this.linkFor(p.k));
          const img = x.querySelector('img');
          img.src = pre.src;
          img.classList.add('in');
        }
      }, 700);
    };
    pre.src = thumbSrc(p.k);
  }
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
          }, fadeImg(thumbSrc(p.k), p.n))))));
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

// ---------- upload (index page only) ----------
const SUPPORTED = /\.(jpe?g|png|gif|webp|heic|heif)$/i;
const hasFiles = (e) => [...(e.dataTransfer?.types || [])].includes('Files');
let uploadTarget = '';
let uploading = false;

// stop the browser from opening a photo dropped outside a card
addEventListener('dragover', (e) => { if (hasFiles(e)) e.preventDefault(); });
addEventListener('drop', (e) => { if (hasFiles(e)) e.preventDefault(); });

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
    if (current?.isIndex) route();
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
