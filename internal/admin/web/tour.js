'use strict';
// First-run help: a short spotlight tour of the nav and a "Getting started"
// checklist on Services that reads live state. Loaded after app.js and uses
// its h(), $, api(), toast() and me. Seen and hidden state is per user, in
// localStorage only (no schema change). Anchors are nav links, so the tour
// survives changes to the pages themselves.

const TOUR_KEY = () => 'sk_tour_v1:' + (me?.user?.id || 'local');
const GS_KEY = () => 'sk_gs_v1:' + (me?.user?.id || 'local');
const narrowNav = () => matchMedia('(max-width:900px)').matches;

const TOUR_STEPS = [
  { at: () => $('nav a[href="#/services"]'), title: 'Your APIs live here',
    text: 'Each API you connect is a service. Its key stays on this server, and agents never see it.' },
  { at: () => $('nav a[href="#/access"]'), title: 'Your agents connect here',
    text: 'Claude, Cursor or any MCP client gets its own key or sign-in. Revoke one any time.' },
  { at: () => $('nav a[href="#/approvals"]'), title: 'You stay in charge',
    text: 'Agents can only call what you allow. Calls you set to Ask wait here for your OK.' },
  { at: () => narrowNav() ? $('#more .menu a[href="#/audit"]') : $('nav > a[href="#/audit"]'), more: true, title: 'Every call is logged',
    text: 'See what each agent called and when. Tokens and bodies are never stored.' },
  { at: () => $('nav a[href="#/access"]'), title: 'Start with your agent', last: true,
    text: 'Connect Claude or another client, then ask it to add an API. It proposes the setup, and you paste the key.' },
];

let tourOpen = null;
function startTour(from) {
  if (tourOpen) return;
  const prevFocus = from || document.activeElement;
  const scrim = h('div', { class: 'tour tour-scrim' });
  const hole = h('div', { class: 'tour tour-hole', 'aria-hidden': 'true' });
  const card = h('div', { class: 'tour panel tour-card', role: 'dialog', 'aria-modal': 'true', 'aria-labelledby': 'tour-title' });
  const more = $('#more');
  const inertEls = [$('header'), $('#main'), $('#toast')].filter(Boolean);
  inertEls.forEach((e) => { e.inert = true; });
  document.body.append(scrim, hole, card);
  // a click in the card must not reach the close-More handler (step 4 opens it)
  card.addEventListener('click', (e) => e.stopPropagation());
  let i = 0, raf = 0;

  const anchor = () => { const el = TOUR_STEPS[i].at(); const r = el?.getBoundingClientRect(); return r && r.width && r.height ? r : null; };
  const place = () => {
    raf = 0;
    const r = anchor(), sheet = matchMedia('(max-width:700px)').matches;
    card.classList.toggle('sheet', sheet);
    card.classList.toggle('center', !r && !sheet);
    hole.hidden = !r;
    if (r) {
      const pad = 5;
      Object.assign(hole.style, { left: r.left - pad + 'px', top: r.top - pad + 'px', width: r.width + pad * 2 + 'px', height: r.height + pad * 2 + 'px' });
      hole.classList.toggle('tour-row', !!TOUR_STEPS[i].more && narrowNav());
    }
    if (sheet || !r) { card.style.left = card.style.top = ''; return; }
    const w = card.offsetWidth, vw = document.documentElement.clientWidth;
    const left = Math.max(12, Math.min(r.left + r.width / 2 - w / 2, vw - w - 12));
    card.style.left = left + 'px';
    card.style.top = r.bottom + 16 + 'px';
    card.style.setProperty('--ax', Math.max(18, Math.min(r.left + r.width / 2 - left, w - 18)) + 'px');
  };
  const later = () => { if (!raf) raf = requestAnimationFrame(place); };
  const ro = 'ResizeObserver' in window ? new ResizeObserver(later) : null;
  ro?.observe($('header'));
  addEventListener('resize', later);
  addEventListener('scroll', later, { capture: true, passive: true });
  window.visualViewport?.addEventListener('resize', later);

  const close = (how) => {
    // leaving by a link or Back isn't a choice: it comes back on a later plain visit
    if (how !== 'left') localStorage.setItem(TOUR_KEY(), how);
    ro?.disconnect();
    removeEventListener('resize', later);
    removeEventListener('scroll', later, { capture: true });
    window.visualViewport?.removeEventListener('resize', later);
    removeEventListener('keydown', keys, true);
    removeEventListener('hashchange', left);
    if (raf) cancelAnimationFrame(raf);
    if (more) more.open = false;
    scrim.remove(); hole.remove(); card.remove();
    inertEls.forEach((e) => { e.inert = false; });
    tourOpen = null;
    if (prevFocus?.isConnected) prevFocus.focus();
    if (how === 'skipped') toast(narrowNav() ? 'Replay it any time from More, Show tour.' : 'Replay it any time from Tour.', 4000);
  };
  const go = (n) => { i = n; draw(); };
  const draw = () => {
    const s = TOUR_STEPS[i];
    if (more) more.open = !!s.more && narrowNav();
    const next = s.last
      ? h('button', { class: 'sm pri', onclick: () => { close('done'); sessionStorage.setItem('sk_connect', '1'); if (location.hash === '#/access') route(); else location.hash = '#/access'; } }, 'Connect an agent')
      : h('button', { class: 'sm pri', onclick: () => go(i + 1) }, 'Next');
    card.replaceChildren(
      h('button', { class: 'sm ghost tour-skip', onclick: () => close('skipped') }, 'Skip tour'),
      h('h3', { id: 'tour-title' }, s.title),
      h('p', { class: 'help', 'aria-live': 'polite' }, h('span', { class: 'sr' }, `Step ${i + 1} of ${TOUR_STEPS.length}. `), s.text),
      h('div', { class: 'tour-foot' },
        h('span', { class: 'tour-dots', 'aria-hidden': 'true' }, ...TOUR_STEPS.map((_, j) => h('i', { class: j === i ? 'on' : '' }))),
        h('span', { class: 'mut tour-n', 'aria-hidden': 'true' }, `${i + 1} of ${TOUR_STEPS.length}`),
        h('span', { class: 'sp' }),
        i ? h('button', { class: 'sm ghost', onclick: () => go(i - 1) }, 'Back') : null,
        s.last ? h('button', { class: 'sm', onclick: () => { close('done'); location.hash = '#/service/new'; } }, 'Add a service myself') : null,
        next));
    card.classList.remove('in'); void card.offsetWidth; card.classList.add('in');
    // the More menu opens a frame later; measure after it has laid out
    place(); requestAnimationFrame(place);
    next.focus();
  };
  const keys = (e) => {
    if (e.key === 'Escape') { e.preventDefault(); close('skipped'); }
    else if (e.key === 'ArrowRight' && !TOUR_STEPS[i].last) { e.preventDefault(); go(i + 1); }
    else if (e.key === 'ArrowLeft' && i) { e.preventDefault(); go(i - 1); }
    else if (e.key === 'Tab') {
      const b = [...card.querySelectorAll('button')];
      const at = b.indexOf(document.activeElement);
      e.preventDefault(); b[(at + (e.shiftKey ? -1 : 1) + b.length) % b.length].focus();
    }
  };
  // moving to another page (a link, Back, a notification) ends the tour
  const left = () => close('left');
  addEventListener('keydown', keys, true);
  addEventListener('hashchange', left);
  tourOpen = { close };
  draw();
}

// Starts once by itself, for someone with nothing set up yet, and only on a
// plain visit: a review link from an agent or a waiting approval wins.
async function maybeStartTour() {
  if (localStorage.getItem(TOUR_KEY()) || sessionStorage.getItem('kh_return')) return;
  if (location.hash && location.hash !== '#/services' && location.hash !== '#/') return;
  try {
    const [svcs, ks, gs] = await Promise.all([api('GET', '/api/services'), api('GET', '/api/keys'), me?.oauth ? api('GET', '/api/grants') : []]);
    if (svcs.length || ks.some((k) => !k.revoked) || gs.length || me?.pending_approvals) return;
  } catch { return; }
  if (location.hash && location.hash !== '#/services' && location.hash !== '#/') return;
  startTour();
}

// Getting started: three steps to a first safe call, each ticked from real
// data. Hides itself once all three are done, or on Hide.
async function gettingStarted(svcs, use) {
  if (localStorage.getItem(GS_KEY())) return null;
  const [ks, gs, props] = await Promise.all([api('GET', '/api/keys').catch(() => []), me?.oauth ? api('GET', '/api/grants').catch(() => []) : [],
    api('GET', '/api/service-suggestions').catch(() => [])]);
  const agent = ks.some((k) => !k.revoked) || gs.length > 0;
  const apiOK = svcs.some((s) => credOK(s));
  const calls = Object.values(use?.services || {}).reduce((n, u) => n + (u.calls || 0), 0);
  const first = calls > 0;
  if (agent && apiOK && first) {
    localStorage.setItem(GS_KEY(), 'done');
    // only a list someone has seen before says well done
    if (sessionStorage.getItem('sk_gs_seen')) toast('Your first call went through. The key stayed here.', 5000);
    return null;
  }
  sessionStorage.setItem('sk_gs_seen', '1');
  const copy = (text) => h('button', { class: 'sm', onclick: () => { navigator.clipboard?.writeText(text); toast('Copied. Paste it to your agent.'); } }, 'Copy');
  const prompt = (text) => h('div', { class: 'gs-prompt' }, h('code', { class: 'mono' }, text), copy(text));
  const todo = !agent ? 0 : !apiOK ? 1 : 2;
  const step = (n, done, title, ...body) => h('li', { class: 'gs-step' + (done ? ' done' : '') + (n === todo ? ' now' : '') },
    h('span', { class: 'gs-n', 'aria-hidden': 'true' }, done ? '✓' : String(n + 1)),
    h('div', {}, h('b', {}, title), done ? h('span', { class: 'chip ok' }, 'done') : null, n === todo && !done ? h('div', { class: 'gs-body' }, ...body) : null));
  const toAccess = () => { sessionStorage.setItem('sk_connect', '1'); location.hash = '#/access'; };
  const hide = () => { localStorage.setItem(GS_KEY(), 'hidden'); box.remove(); toast('Hidden. Take the tour any time from Tour.'); };
  const box = h('div', { class: 'panel gs', id: 'getting-started' },
    h('div', { class: 'row gs-head' }, h('h3', {}, 'Getting started'), h('span', { class: 'mut' }, 'Three steps to a first safe call'), h('span', { class: 'sp' }),
      h('button', { class: 'sm ghost', onclick: (e) => startTour(e.target) }, 'Take the tour'),
      h('button', { class: 'sm ghost', onclick: hide }, 'Hide')),
    h('ol', { class: 'gs-list' },
      step(0, agent, 'Connect an agent',
        h('p', { class: 'help' }, 'Give Claude, Cursor or any MCP client its own way in.'),
        h('button', { class: 'sm pri', onclick: toAccess }, 'Connect an agent')),
      step(1, apiOK, 'Add an API',
        props.length ? h('div', { class: 'row' }, h('span', {}, 'Your agent proposed ', h('b', {}, props[0].name), '.'),
          h('button', { class: 'sm pri', onclick: () => { location.hash = '#/proposal/' + props[0].id; } }, 'Review and add the key'))
          : [h('p', { class: 'help' }, 'Ask your agent to set it up. It proposes the service, and you paste the key on the page it links.'),
            prompt('Use sparekey to set up the <app name> API for me.'),
            h('p', { class: 'help' }, h('a', { href: '#/service/new' }, 'Or add it yourself'))]),
      step(2, first, 'Make a first call',
        h('p', { class: 'help' }, 'Ask for something small. Changes wait for you in Approvals.'),
        prompt('Use sparekey to read something small from <app name>.'))));
  return box;
}

// Access opened from the tour or the checklist: put the cursor where a new
// client starts.
function connectIntent() {
  if (!sessionStorage.getItem('sk_connect')) return;
  sessionStorage.removeItem('sk_connect');
  const app = $('#main details:has(input[aria-label="MCP server URL"])');
  if (app) app.open = true;
  const name = $('#main input[aria-label="Key name"]');
  if (!name) return;
  if (!name.value) name.value = 'my-agent';
  name.closest('.row')?.after(h('p', { class: 'help gs-hint', id: 'connect-hint' },
    'Name it after the client, then Create key. You get the setup for Claude Code, Cursor and others, ready to copy.',
    app ? ' Using claude.ai or ChatGPT? Use Connect an app instead: no key needed.' : ''));
  name.focus(); name.select();
}

document.querySelectorAll('.tourbtn').forEach((b) => b.addEventListener('click', (e) => { const m = $('#more'); if (m) m.open = false; startTour(e.currentTarget); }));
