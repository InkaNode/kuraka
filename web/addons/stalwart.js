(() => {
  'use strict';
  const navGroup = 'button[data-state][aria-expanded]';
  const search = '[data-slot="dialog-content"] [data-slot="command"]';
  const searchItems = `${search} [data-slot="command-item"]`;
  const logo = ':is(img, svg, span.font-display):not([data-kuraka-logo])';
  const probes = {
    sidebar: '#app-sidebar',
    'sidebar-toggle': 'header [aria-controls="app-sidebar"][aria-expanded]',
    'nav-links': `#app-sidebar nav :is(a[href], button[aria-describedby], ${navGroup})`,
    'user-menu': 'header [data-slot="dropdown-menu-trigger"]',
    'brand-logo': `header a:is([href="/"], [href="/admin"], [href="/admin/"], [href="/account"], [href="/account/"]) > ${logo}, `
      + `#root .tile:has(form #username) > div > ${logo}, #root > div > header > svg.h-7[aria-label], `
      + '#logo-wrap > :is(img:not([data-kuraka-logo]), svg[aria-label="Stalwart"])',
    'search-items': `${searchItems}[data-value*="|"]`,
  };
  const managed = new Set(['x:Account/User', 'x:Tenant', 'x:Domain', 'x:DkimSignature']);
  const failed = new Set();
  const loaded = document.readyState === 'complete' ? Promise.resolve()
    : new Promise(resolve => window.addEventListener('load', resolve, { once: true }));
  // Admins also reach the Management section from /account.
  const admin = () => /^\/(?:admin|account)(?:\/|$)/.test(location.pathname)
    && !/\/(?:login|oauth\/callback|bootstrap)(?:\/|$)/.test(location.pathname);
  const shell = () => document.querySelector('#root > div > div > main');
  let schema = null, schemaToken = '', schemaRequest, ready = false, checking = false;
  let queued = false, showAll = false, brandedTitle = '';
  // New key: the fork's kuraka.showAll could keep everything shown; hidden is the default.
  const showAllKey = 'kuraka.addon.stalwart.showAll';
  try { showAll = localStorage.getItem(showAllKey) === 'true'; } catch { /* Use the default. */ }

  fetch('/_kuraka/addon/stalwart.json').then(response => {
    if (!response.ok) throw new Error('Stalwart customization unavailable');
    return response.json();
  }).then(config => {
    if (config.disabled) return;
    document.documentElement.classList.add('kuraka-stalwart');
    const base = document.querySelector('base') ? new URL(document.baseURI).pathname.replace(/\/+$/, '') : '';
    const toggle = document.createElement('button');
    toggle.type = 'button';
    toggle.addEventListener('click', () => {
      showAll = !showAll;
      try { localStorage.setItem(showAllKey, String(showAll)); } catch { /* Retain the in-memory choice. */ }
      schedule();
    });
    function hiddenView(view) {
      if (!view) return false;
      const object = schema?.objects[view];
      const resolved = object?.type === 'view' ? schema.objects[object.objectName] : object;
      const backing = view.startsWith('Dashboard/') || view === 'CustomComponent/Dashboard' ? schema?.objects['x:Metric'] : resolved;
      return managed.has(view) || view === 'CustomComponent/LiveTracing' || !!backing?.enterprise;
    }
    // Same shape as WebUI navTree.ts: top-level { link } / { container }, nested { type }.
    function navNode(item) {
      const link = item.link || (item.type === 'link' ? item : null);
      if (link) return { view: link.viewName };
      const box = item.container || (item.type === 'container' ? item : null);
      return box ? { name: box.name, children: (box.items || []).map(navNode).filter(Boolean) } : null;
    }
    // frugal: links upstream hides for permissions count as shown, so a group mixing
    // those with Enterprise links stays visible; the fork hid it.
    const allHidden = nodes => nodes.every(node => node.view ? hiddenView(node.view) : allHidden(node.children));
    function loadSchema(retry = false) {
      if (!admin() || schema || schemaRequest) return schemaRequest;
      // Same endpoint and persisted bearer token as services/jmap/client.ts and authStore.ts.
      let token;
      try { token = JSON.parse(sessionStorage.getItem('stalwart-auth'))?.state?.accessToken; } catch { return; }
      if (!token || (token === schemaToken && !retry)) return;
      schemaToken = token;
      // Stalwart can redirect to the immutable /api/schema/<hash> URL.
      schemaRequest = fetch('/api/schema', { headers: { Authorization: `Bearer ${token}` }, mode: 'same-origin' })
        .then(response => { if (!response.ok) throw new Error('Schema unavailable'); return response.json(); })
        .then(value => {
          if (value?.objects && typeof value.objects === 'object' && !Array.isArray(value.objects) && Array.isArray(value.layouts)) {
            schema = value;
            failed.delete('view-schema');
          }
        })
        .catch(() => { /* The compatibility check retries before restoring navigation. */ })
        .finally(() => { schemaRequest = null; schedule(); });
      return schemaRequest;
    }
    function setHidden(node, hide) {
      if (hide && !node.hasAttribute('data-kuraka-hidden')) node.setAttribute('data-kuraka-hidden', '');
      if (!hide && node.hasAttribute('data-kuraka-hidden')) node.removeAttribute('data-kuraka-hidden');
    }
    function apply() {
      queued = false;
      loadSchema();
      if (config.name && document.title !== brandedTitle && document.title.includes('Stalwart WebUI')) {
        brandedTitle = document.title.replace('Stalwart WebUI', () => config.name);
        document.title = brandedTitle;
      }
      // OAuth /login names Stalwart's own WebUI client; CSS hides its #app-tile logo.
      const loginTitle = document.getElementById('title');
      if (loginTitle?.textContent.includes('Stalwart Web Interface')) {
        if (!loginTitle.hasAttribute('data-kuraka-client')) loginTitle.setAttribute('data-kuraka-client', '');
        if (config.name) loginTitle.textContent = loginTitle.textContent.replace('Stalwart Web Interface', () => config.name);
      }
      if (config.icon) {
        const icons = document.querySelectorAll('link[rel~="icon"]');
        const targets = icons.length ? icons : [document.head.appendChild(document.createElement('link'))];
        targets.forEach(link => {
          if (link.getAttribute('href') !== config.icon) link.setAttribute('href', config.icon);
          if (!link.hasAttribute('rel')) link.setAttribute('rel', 'icon');
          link.removeAttribute('type');
        });
      }
      if (config.logo && !failed.has('brand-logo')) document.querySelectorAll(probes['brand-logo']).forEach(original => {
        if (original.tagName.toLowerCase() === 'img') {
          if (!original.hasAttribute('data-kuraka-src')) original.setAttribute('data-kuraka-src', original.getAttribute('src') || '');
          if (original.getAttribute('src') !== config.logo) original.setAttribute('src', config.logo);
        } else if (!original.hasAttribute('data-kuraka-logo-original')) {
          const image = document.createElement('img');
          image.src = config.logo; image.alt = config.name || original.getAttribute('aria-label') || original.textContent.trim();
          image.className = 'h-7 w-auto max-w-[220px] object-contain';
          image.setAttribute('data-kuraka-logo', '');
          // Keep React's original node in place, so reconciliation can still remove it.
          original.setAttribute('data-kuraka-logo-original', ''); original.after(image);
        }
      });
      document.querySelectorAll('[data-kuraka-logo]').forEach(image => {
        if (!image.previousElementSibling?.hasAttribute('data-kuraka-logo-original')) image.remove();
      });
      const trigger = document.querySelector(probes['user-menu']);
      const menu = !failed.has('user-menu') && trigger && document.getElementById(trigger.getAttribute('aria-controls'));
      const patchedViews = trigger?.hasAttribute('data-kuraka-views');
      const hide = admin() && schema && !patchedViews && !showAll
        && !['sidebar', 'sidebar-toggle', 'nav-links', 'view-schema'].some(id => failed.has(id));
      document.querySelectorAll('[data-kuraka-hidden]').forEach(node => setHidden(node, false));
      if (hide) {
        document.querySelectorAll('#app-sidebar nav a[href]').forEach(link => {
          let path;
          try { path = decodeURIComponent(new URL(link.href, location.href).pathname); } catch { return; }
          const view = (base && path.startsWith(`${base}/`) ? path.slice(base.length) : path).replace(/^\/[^/]+\//, '');
          setHidden(link, hiddenView(view));
        });
        document.querySelectorAll('#app-sidebar nav button[aria-describedby]').forEach(node => setHidden(node, !!node.querySelector('svg.lucide-lock')));
        if (!failed.has('search-items')) document.querySelectorAll(probes['search-items']).forEach(node => {
          setHidden(node, hiddenView(node.getAttribute('data-value').split('|')[2]));
        });
        // The fork hid groups and sections left without links, and the Try Enterprise menu item.
        const layouts = (schema?.layouts || []).map(layout => ({ name: layout.name, children: (layout.items || []).map(navNode).filter(Boolean) }));
        const nav = document.querySelector('#app-sidebar nav[aria-label]');
        const section = layouts.find(layout => layout.name === nav?.getAttribute('aria-label'));
        if (section) {
          const shown = new Set(), gone = new Set();
          const walk = nodes => nodes.forEach(node => {
            if (node.view) return;
            (allHidden(node.children) ? gone : shown).add(node.name);
            walk(node.children);
          });
          walk(section.children);
          // Radix sets data-state and aria-expanded even when the group is collapsed.
          nav.querySelectorAll(navGroup).forEach(button => {
            const name = button.querySelector('span.truncate')?.textContent;
            if (gone.has(name) && !shown.has(name)) setHidden(button.parentElement, true);
          });
        }
        document.querySelectorAll('#app-sidebar [role="group"] button[aria-label]:not([aria-pressed="true"])').forEach(button => {
          const layout = layouts.find(item => item.name === button.getAttribute('aria-label'));
          if (layout && allHidden(layout.children)) setHidden(button, true);
        });
        if (menu) menu.querySelectorAll('[data-slot="dropdown-menu-group"] [data-slot="dropdown-menu-item"]').forEach(item => {
          const layout = layouts.find(entry => entry.name === item.textContent.trim());
          if (layout && layout.name !== nav?.getAttribute('aria-label') && allHidden(layout.children)) setHidden(item, true);
        });
        if (menu) menu.querySelectorAll('[data-slot="dropdown-menu-item"]:has(svg.lucide-sparkles)').forEach(item => {
          setHidden(item, true);
          if (item.nextElementSibling?.matches('[data-slot="dropdown-menu-separator"]')) setHidden(item.nextElementSibling, true);
        });
      }
      const target = admin() && !patchedViews ? menu || (!failed.has('sidebar') && document.querySelector(probes.sidebar)) : null;
      if (target) {
        const es = (document.documentElement.lang || navigator.language).toLowerCase().startsWith('es');
        const label = showAll
          ? (es ? 'Ocultar opciones de Kuraka y Enterprise' : 'Hide Kuraka and Enterprise items')
          : (es ? 'Mostrar opciones de Kuraka y Enterprise' : 'Show Kuraka and Enterprise items');
        if (toggle.textContent !== label) toggle.textContent = label;
        const classes = 'flex items-center gap-2 rounded-lg px-2.5 py-1.5 text-sm text-muted-foreground hover:bg-muted focus-visible:ring-2';
        if (toggle.className !== classes) toggle.className = classes;
        const pressed = String(showAll);
        if (toggle.getAttribute('aria-pressed') !== pressed) toggle.setAttribute('aria-pressed', pressed);
        if (toggle.parentNode !== target) target.append(toggle);
      } else toggle.remove();
      if (ready && !checking && admin() && shell()) void check();
    }
    function schedule() { if (!queued) { queued = true; requestAnimationFrame(apply); } }
    // cmdk keeps its React item registry: never activate a visually hidden result.
    document.addEventListener('keydown', event => {
      if (event.key === 'Enter' && event.target.closest(search)?.querySelector('[data-selected="true"][data-kuraka-hidden]')) {
        event.preventDefault(); event.stopImmediatePropagation();
      }
    }, true);
    new MutationObserver(schedule).observe(document.documentElement, {
      subtree: true, childList: true, characterData: true, attributes: true,
      attributeFilter: ['href', 'src', 'lang', 'aria-controls', 'aria-expanded', 'data-value'],
    });
    window.addEventListener('popstate', schedule);
    window.addEventListener('storage', event => {
      if (event.key === showAllKey) { showAll = event.newValue === 'true'; schedule(); }
    });
    apply();
    function missingProbes() {
      if (!admin()) return null;
      const missing = [];
      // Login, session startup, bootstrap and WebUI's own load error (a div[role=alert],
      // e.g. server down) render without the portal shell: nothing to judge there.
      if (!shell()) return null;
      const expected = ['brand-logo', 'user-menu', 'sidebar-toggle'];
      // Sidebar can legitimately be closed on mobile or by user choice.
      if (document.querySelector(`${probes['sidebar-toggle']}[aria-expanded="true"]`)) expected.push('sidebar', 'nav-links');
      if (document.querySelector(searchItems)) expected.push('search-items');
      missing.push(...expected.filter(id => !document.querySelector(probes[id])));
      if (!schema && schemaToken) missing.push('view-schema');
      return schemaToken || missing.length ? missing : null;
    }
    async function check() {
      checking = true;
      await loadSchema();
      let missing = missingProbes();
      if (!missing || missing.length) {
        await new Promise(resolve => setTimeout(resolve, 2000));
        await loadSchema(true);
        missing = missingProbes();
      }
      if (!missing) { checking = false; return; }
      missing.forEach(id => failed.add(id));
      if (failed.has('brand-logo')) {
        document.querySelectorAll('[data-kuraka-logo]').forEach(node => node.remove());
        document.querySelectorAll('[data-kuraka-logo-original]').forEach(node => node.removeAttribute('data-kuraka-logo-original'));
        document.querySelectorAll('[data-kuraka-src]').forEach(node => { node.setAttribute('src', node.getAttribute('data-kuraka-src')); node.removeAttribute('data-kuraka-src'); });
      }
      schedule();
      const key = 'kuraka.addon.stalwart.ok';
      try {
        if (missing.length) sessionStorage.removeItem(key);
        else if (sessionStorage.getItem(key)) return;
      } catch { /* Storage can be blocked. */ }
      const meta = document.querySelector('meta[name="app-version"], meta[name="application-version"]');
      const version = (meta?.content || '').slice(0, 40);
      try {
        const response = await fetch('/_kuraka/addon/stalwart/report', {
          method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ version, missing }),
        });
        if (response.ok && !missing.length) {
          try { sessionStorage.setItem(key, 'true'); } catch { /* Keep working without storage. */ }
        }
      } catch { /* Reporting must not interrupt Stalwart. */ }
    }
    loaded.then(() => setTimeout(() => { ready = true; schedule(); }, 5000));
  }).catch(() => { /* Preserve the original UI when configuration is unavailable. */ });
})();
