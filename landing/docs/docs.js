// the search, the copy buttons and the menu on a phone; without it all pages still work
const nav = document.querySelector('.nav');
if (matchMedia('(max-width: 860px)').matches) nav.open = false;
else { const here = nav.querySelector('[aria-current]'); if (here.offsetTop > nav.clientHeight) nav.scrollTop = here.offsetTop - 120; }
matchMedia('(max-width: 860px)').addEventListener('change', e => { nav.open = !e.matches; });

const german = document.documentElement.lang === 'de';
for (const pre of document.querySelectorAll('main pre')) {
  const box = document.createElement('div'), b = document.createElement('button');
  box.className = 'box'; b.className = 'copy'; b.type = 'button'; b.textContent = german ? 'Kopieren' : 'Copy';
  b.onclick = async () => {
    // a command with a comment behind it works without the comment too
    try { await navigator.clipboard.writeText(pre.innerText.trimEnd()); b.textContent = german ? 'Kopiert' : 'Copied'; } catch { b.textContent = german ? 'Ging nicht' : 'Failed'; }
    setTimeout(() => { b.textContent = german ? 'Kopieren' : 'Copy'; }, 1500);
  };
  pre.tabIndex = 0;
  pre.replaceWith(box); box.append(pre, b);
}

const q = document.getElementById('q'), hits = document.getElementById('hits');
let index, at = -1;
const load = () => index ??= fetch(q.dataset.index).then(r => r.json()).catch(() => { index = undefined; return []; });
const text = (tag, s) => { const e = document.createElement(tag); e.textContent = s; return e; };

function find(pages, words) {
  const out = [];
  for (const p of pages) {
    const title = p.t.toLowerCase(), body = p.w.toLowerCase();
    if (!words.every(w => title.includes(w) || body.includes(w))) continue;
    const head = (p.h || []).find(h => words.every(w => h.Text.toLowerCase().includes(w)));
    let score = 0;
    for (const w of words) score += (title.includes(w) ? 50 : 0) + Math.min(body.split(w).length - 1, 10);
    out.push({ p, head, score: score + (head ? 30 : 0), pos: Math.max(0, body.indexOf(words[0])) });
  }
  return out.sort((a, b) => b.score - a.score).slice(0, 8);
}

async function search() {
  const words = q.value.toLowerCase().split(/\s+/).filter(Boolean);
  at = -1;
  q.removeAttribute('aria-activedescendant');
  if (!words.length || q.value.trim().length < 2) { hits.hidden = true; return; }
  const asked = q.value, found = find(await load(), words);
  if (asked !== q.value) return; // somebody typed on
  hits.replaceChildren(...found.map(({ p, head, pos }) => {
    const a = document.createElement('a');
    a.href = p.u + (head ? '#' + head.ID : '');
    a.append(text('b', p.t + (head ? ' › ' + head.Text : '')));
    const from = Math.max(0, pos - 40), part = p.w.slice(from, pos + 90), i = part.toLowerCase().indexOf(words[0]);
    if (i < 0) a.append(part); else a.append((from ? '…' : '') + part.slice(0, i), text('mark', part.slice(i, i + words[0].length)), part.slice(i + words[0].length) + '…');
    return a;
  }));
  if (!found.length) hits.append(text('p', q.dataset.none));
  hits.hidden = false;
}
q.addEventListener('focus', load, { once: true });
q.addEventListener('input', search);
q.form.addEventListener('submit', e => { e.preventDefault(); (hits.querySelector('a.on') || hits.querySelector('a'))?.click(); });
q.addEventListener('keydown', e => {
  const all = [...hits.querySelectorAll('a')];
  if (e.key === 'Escape') { hits.hidden = true; return; }
  if (!all.length || e.key !== 'ArrowDown' && e.key !== 'ArrowUp') return;
  e.preventDefault();
  at = (at + (e.key === 'ArrowDown' ? 1 : -1) + all.length) % all.length;
  all.forEach((a, i) => a.classList.toggle('on', i === at));
  all[at].scrollIntoView({ block: 'nearest' });
});
hits.addEventListener('click', () => { hits.hidden = true; q.blur(); });
document.addEventListener('click', e => { if (!q.form.contains(e.target)) hits.hidden = true; });
document.addEventListener('keydown', e => { if (e.key === '/' && !/INPUT|TEXTAREA/.test(document.activeElement.tagName)) { e.preventDefault(); q.focus(); } });
