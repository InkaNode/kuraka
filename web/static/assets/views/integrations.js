import '../i18n/integrations.js';
import { h, mount } from '../core/h.js';
import { api, ApiError, errorMessage } from '../core/api.js';
import { t, formatDate } from '../core/i18n.js';
import { META_APPS, META_LOGIN_DOCS, META_SIGNUP_DOCS } from '../core/links.js';
import { button, card, checkbox, field, textInput, select, pageHeader, table, emptyState, modal, confirmDialog, formError, toast, secretOnce, copyButton } from '../core/ui.js';

export async function integrationsView(ctx) {
  const { me } = ctx;
  const admin = me.role === 'superadmin';
  const [dns, helpdesks, tenants, metaApp] = await Promise.all([
    api('GET', '/dns-providers'), api('GET', '/helpdesks'), admin ? api('GET', '/tenants') : [], admin ? api('GET', '/meta-app') : null,
  ]);
  const rows = { dns, helpdesks };
  const paths = { dns: '/dns-providers', helpdesks: '/helpdesks' };
  const tenantNames = new Map(tenants.map(tenant => [tenant.id, tenant.name]));
  const tenantName = id => tenantNames.get(id) || t(!admin && id === me.tenant_id ? 'integrations.ownTenant' : 'integrations.unknownTenant', { id });
  const dnsBody = h('div');
  const helpdeskBody = h('div');
  const root = h('div', { class: 'stack gap-3' });

  function tenantSelect(global = false) {
    return select({ name: 'tenant_id', required: !global, value: '', options: [
      { value: '', label: t(global ? 'integrations.global' : 'integrations.chooseTenant') },
      ...tenants.map(tenant => ({ value: String(tenant.id), label: tenant.name })),
    ] });
  }

  const activating = new Set();

  function helpdeskURL(row) {
    // Treat stored URLs as untrusted; only web links may be opened.
    try {
      const url = new URL(row.url);
      // Provisioned desks store their internal URL; the browser opens the public host.
      if (/^kuraka-[a-z0-9-]+-desk$/.test(url.hostname) && row.name.length <= 253 && /^(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$/i.test(row.name)) {
        url.protocol = 'https:'; url.host = row.name; url.port = ''; url.pathname = '/'; url.search = ''; url.hash = '';
      }
      if (['http:', 'https:'].includes(url.protocol) && !url.username && !url.password) {
        return h('a', { class: 'mono', href: url.href, target: '_blank', rel: 'noopener' }, url.href);
      }
    } catch { /* Invalid stored values remain plain text. */ }
    return h('span', { class: 'mono' }, row.url);
  }

  function render() {
    for (const [kind, body] of [['dns', dnsBody], ['helpdesks', helpdeskBody]]) {
      const isDNS = kind === 'dns';
      mount(body, table({ rows: rows[kind], empty: emptyState({
        icon: isDNS ? 'globe' : 'inbox',
        title: t(isDNS ? 'integrations.dnsEmpty' : 'integrations.helpdeskEmpty'),
        text: t(isDNS ? 'integrations.dnsEmptyHelp' : 'integrations.helpdeskEmptyHelp'),
      }), columns: [
        { label: t('integrations.name'), render: row => row.name },
        { label: t(isDNS ? 'integrations.scope' : 'integrations.tenant'), render: row => row.tenant_id == null ? t('integrations.global') : tenantName(row.tenant_id) },
        isDNS ? { label: t('integrations.created'), render: row => formatDate(row.created_at) }
          : { label: t('integrations.url'), render: helpdeskURL },
        ...(!isDNS ? [{ label: t('integrations.status'), render: row => t(`integrations.${row.status}`) }] : []),
        { label: t('integrations.actions'), render: row => h('div', { class: 'row gap-1' },
          !isDNS && row.status === 'pending' ? button({ label: t('integrations.activate'), disabled: activating.has(row.id), onClick: () => activate(row) }) : null,
          admin && !isDNS && row.status === 'ready' ? button({ label: t('integrations.account'), onClick: () => createAccount(row) }) : null,
          button({
            label: t('delete'), icon: 'trash', variant: 'danger',
            ariaLabel: t('integrations.deleteLabel', { name: row.name }), onClick: event => remove(kind, row, event),
          })) },
      ] }));
    }
  }

  async function activate(row, silent = false) {
    if (activating.has(row.id)) return;
    activating.add(row.id); render();
    try {
      const result = await api('POST', `/helpdesks/${encodeURIComponent(row.id)}/activate`);
      rows.helpdesks = rows.helpdesks.map(entry => entry.id === row.id ? result : entry);
      if (!silent && root.isConnected) toast(t('integrations.activated'));
    } catch (err) {
      if (!silent && root.isConnected) toast(err.code === 'helpdesk_not_ready' ? t('integrations.notReady') : errorMessage(err), 'danger');
    } finally { activating.delete(row.id); render(); }
  }

  async function remove(kind, row, event) {
    const trigger = event.currentTarget;
    if (trigger.disabled) return;
    trigger.disabled = true;
    try {
      if (!await confirmDialog({ title: t('integrations.deleteTitle'),
        message: t(kind === 'dns' ? 'integrations.deleteDNS' : 'integrations.deleteHelpdesk', { name: row.name }),
        danger: true, confirmLabel: t('delete') })) return;
      await api('DELETE', `${paths[kind]}/${encodeURIComponent(row.id)}`);
      rows[kind] = rows[kind].filter(entry => entry.id !== row.id);
      render();
      if (root.isConnected) toast(t('integrations.deleted'));
    } catch (err) { if (root.isConnected) toast(errorMessage(err), 'danger'); }
    finally { trigger.disabled = false; }
  }

  function connect(kind) {
    const isDNS = kind === 'dns';
    let busy = false;
    let closed = false;
    const name = textInput({ name: 'name', required: true, autocomplete: 'off' });
    const tenant = admin ? tenantSelect(isDNS) : null;
    const secret = textInput({ name: isDNS ? 'token' : 'api_secret', type: 'password', required: true, autocomplete: 'off', spellcheck: 'false' });
    const url = isDNS ? null : textInput({ name: 'url', type: 'url', required: true, autocomplete: 'off', spellcheck: 'false' });
    const key = isDNS ? null : textInput({ name: 'api_key', required: true, autocomplete: 'off', spellcheck: 'false' });
    const controls = [name, tenant, secret, url, key].filter(Boolean);
    const title = t(isDNS ? 'integrations.connectDNS' : 'integrations.connectHelpdesk');
    const submit = button({ label: title, variant: 'primary', type: 'submit', disabled: admin && !isDNS && !tenants.length });
    const form = h('form', { class: 'stack gap-2', onsubmit: async event => {
      event.preventDefault();
      if (busy || !form.reportValidity()) return;
      formError(form, null);
      if (!name.value.trim() || !secret.value.trim()) {
        formError(form, new ApiError(422, 'invalid_input')); return;
      }
      if (!isDNS) {
        try {
          const parsed = new URL(url.value.trim());
          if (!['http:', 'https:'].includes(parsed.protocol) || !parsed.hostname || parsed.username || parsed.password || parsed.search || parsed.hash) throw new Error();
        } catch { formError(form, new Error(t('integrations.urlHelp'))); url.focus(); return; }
      }
      const payload = { name: name.value.trim(), tenant_id: admin ? (tenant.value ? Number(tenant.value) : null) : me.tenant_id,
        kind: isDNS ? 'cloudflare' : 'libredesk',
        ...(isDNS ? { token: secret.value } : { url: url.value.trim(), api_key: key.value, api_secret: secret.value }),
      };
      busy = true; submit.disabled = true; controls.forEach(input => { input.disabled = true; });
      form.setAttribute('aria-busy', 'true');
      try {
        const result = await api('POST', paths[kind], payload);
        rows[kind] = [...rows[kind], result]; render();
        if (!closed) { dialog.close(); toast(t('integrations.connected')); }
      } catch (err) {
        if (!closed) formError(form, ['upstream_error', 'helpdesk_error', 'cloudflare_unavailable'].includes(err.code)
          ? new Error(t(isDNS ? 'integrations.dnsVerification' : 'integrations.helpdeskVerification')) : err);
      } finally {
        busy = false; submit.disabled = false; controls.forEach(input => { input.disabled = false; });
        form.removeAttribute('aria-busy');
        delete payload.token; delete payload.api_key; delete payload.api_secret;
      }
    } }, field({ label: t('integrations.name'), input: name }),
    tenant ? field({ label: t(isDNS ? 'integrations.scope' : 'integrations.tenant'), input: tenant }) : null,
    url ? field({ label: t('integrations.url'), input: url, help: t('integrations.urlHelp') }) : null,
    key ? field({ label: t('integrations.apiKey'), input: key }) : null,
    isDNS ? h('div', { class: 'stack gap-1' }, h('p', { class: 'muted' }, t('integrations.tokenGuide')),
      h('ul', { class: 'stack gap-1 muted' }, ['existing', 'new', 'redirect'].map(k => h('li', {}, t(`integrations.tokenGuide.${k}`))))) : null,
    field({ label: t(isDNS ? 'integrations.token' : 'integrations.apiSecret'), input: secret }),
    admin && !isDNS && !tenants.length ? h('p', { class: 'help' }, t('integrations.noTenants')) : null, submit);
    const dialog = modal({ title, body: form, onClose: () => { closed = true; secret.value = ''; if (key) key.value = ''; },
      actions: [button({ label: t('cancel'), onClick: () => dialog.close() })] });
  }

  function createAccount(row) {
    let busy = false;
    let closed = false;
    const mode = select({ name: 'mode', value: 'self', options: [
      { value: 'self', label: t('integrations.accountSelf', { email: me.email }) }, { value: 'other', label: t('integrations.accountOther') },
    ] });
    const password = h('input', { type: 'password', name: 'password', autocomplete: 'current-password' });
    const name = textInput({ name: 'name', maxlength: 200, autocomplete: 'off' });
    const email = h('input', { type: 'email', name: 'email', autocomplete: 'off', spellcheck: 'false' });
    const role = select({ name: 'role', value: 'Admin', options: ['Admin', 'Agent'].map(value => ({ value, label: t(`integrations.role.${value}`) })) });
    const keepSynced = checkbox({ label: t('integrations.accountSync'), checked: true });
    const selfFields = h('div', { class: 'stack gap-2' },
      field({ label: t('integrations.accountPassword'), input: password, help: t('integrations.accountPasswordHelp') }), keepSynced);
    const otherFields = h('div', { class: 'stack gap-2' }, field({ label: t('integrations.name'), input: name }), field({ label: t('integrations.accountEmail'), input: email }));
    function sync() {
      const self = mode.value === 'self';
      selfFields.hidden = !self; otherFields.hidden = self;
      password.required = self; name.required = !self; email.required = !self;
    }
    mode.addEventListener('change', sync); sync();
    const submit = button({ label: t('create'), variant: 'primary', type: 'submit' });
    const inputs = h('div', { class: 'stack gap-2' }, h('p', { class: 'muted' }, t('integrations.systemHelp')),
      field({ label: t('integrations.accountFor'), input: mode }), selfFields, otherFields, field({ label: t('integrations.accountRole'), input: role }));
    const form = h('form', { class: 'stack gap-2', onsubmit: async event => {
      event.preventDefault();
      if (busy || !form.reportValidity()) return;
      const self = mode.value === 'self';
      busy = true; submit.disabled = true; inputs.inert = true; form.setAttribute('aria-busy', 'true'); formError(form, null);
      try {
        const body = self ? { mode: 'self', password: password.value, role: role.value, sync: keepSynced.querySelector('input').checked }
          : { mode: 'other', name: name.value.trim(), email: email.value.trim(), role: role.value };
        const result = await api('POST', `/helpdesks/${encodeURIComponent(row.id)}/agents`, body);
        if (!closed) dialog.close();
        if (!root.isConnected) return;
        if (result.password) {
          secretOnce({ title: t('integrations.accountCreated', { email: result.email }), label: t('integrations.password'), secret: result.password });
          toast(t('integrations.accountSignIn', { url: result.url, email: result.email }));
        } else toast(t('integrations.accountSame', { url: result.url, email: result.email }));
      } catch (err) {
        if (!closed) formError(form, err.code === 'conflict' ? new Error(t('integrations.accountExists'))
          : self && err.code === 'invalid_credentials' ? new Error(t('integrations.wrongPassword')) : err);
      } finally { busy = false; submit.disabled = false; inputs.inert = false; form.removeAttribute('aria-busy'); }
    } }, inputs, submit);
    const dialog = modal({ title: t('integrations.accountTitle', { name: row.name }), body: form,
      onClose: () => { closed = true; password.value = ''; }, actions: [button({ label: t('cancel'), onClick: () => dialog.close() })] });
  }

  function bundleForm() {
    const tenant = tenantSelect();
    const host = textInput({ name: 'host', required: true, placeholder: 'desk.example.com', autocomplete: 'off', spellcheck: 'false' });
    let busy = false;
    const submit = button({ label: t('integrations.bundle'), icon: 'download', type: 'submit', disabled: !tenants.length });
    const form = h('form', { class: 'stack gap-2', onsubmit: async event => {
      event.preventDefault();
      if (busy || !form.reportValidity()) return;
      busy = true; submit.disabled = true; tenant.disabled = true; host.disabled = true;
      form.setAttribute('aria-busy', 'true'); formError(form, null);
      try {
        let response;
        try { response = await fetch('/api/v1/helpdesks/provision', {
          method: 'POST', credentials: 'same-origin', headers: { Accept: 'application/json', 'Content-Type': 'application/json' },
          body: JSON.stringify({ tenant_id: Number(tenant.value), host: host.value.trim().toLowerCase() }),
        }); }
        catch { throw new ApiError(0, 'network'); }
        if (!response.ok) {
          if (response.status === 401) window.dispatchEvent(new Event('auth:lost'));
          const data = await response.json().catch(() => null);
          throw new ApiError(response.status, data?.error?.code || 'internal_error');
        }
        const blob = await response.blob();
        if (!form.isConnected) return;
        const disposition = response.headers.get('Content-Disposition') || '';
        const match = /filename\s*=\s*(?:"([^"]+)"|([^;]+))/i.exec(disposition);
        const filename = (match?.[1] || match?.[2] || t('integrations.bundleFilename', { tenant: tenant.value })).trim().replace(/[\\/\x00-\x1f\x7f]/g, '_');
        const objectURL = URL.createObjectURL(blob);
        const link = h('a', { href: objectURL, download: filename, hidden: true });
        try { document.body.append(link); link.click(); }
        finally { link.remove(); setTimeout(() => URL.revokeObjectURL(objectURL), 1000); }
        const dns = response.headers.get('X-Kuraka-DNS');
        if (['created', 'exists', 'manual', 'error'].includes(dns)) toast(t(`integrations.dns.${dns}`, { host: host.value.trim().toLowerCase() }), ['manual', 'error'].includes(dns) ? 'warn' : 'ok');
        rows.helpdesks = await api('GET', '/helpdesks'); render();
      } catch (err) {
        if (form.isConnected) formError(form, err.code === 'conflict' ? new Error(t('integrations.provisionConflict')) : err instanceof ApiError ? err : new Error(t('integrations.bundleError')));
      } finally { busy = false; submit.disabled = !tenants.length; tenant.disabled = false; host.disabled = false; form.removeAttribute('aria-busy'); }
    } }, h('h3', {}, t('integrations.bundle')), h('p', { class: 'muted' }, t('integrations.bundleHelp')),
    !tenants.length ? h('p', { class: 'help' }, t('integrations.noTenants')) : null,
    field({ label: t('integrations.tenant'), input: tenant }), field({ label: t('integrations.host'), input: host }), submit);
    return form;
  }

  // metaCard holds the installation's Meta app, which every domain's
  // Connect with Meta button uses.
  function metaCard() {
    const body = h('div', { class: 'stack gap-2' });
    let app = metaApp;
    const copyRow = (value, label) => h('div', { class: 'row gap-1' }, textInput({ class: 'mono grow', readonly: true, value, spellcheck: 'false', 'aria-label': label }), copyButton(value));
    const link = (href, key) => h('a', { href, target: '_blank', rel: 'noopener noreferrer' }, t(key));
    const step = (key, extra) => h('li', { class: 'stack gap-1' }, h('span', {}, t(key)), extra);
    function show() {
      mount(body,
        h('div', { class: 'row gap-2' }, h('h2', { class: 'grow' }, t('integrations.meta')),
          app.configured ? button({ label: t('delete'), icon: 'trash', variant: 'danger', onClick: remove }) : null,
          button({ label: t(app.configured ? 'integrations.metaEdit' : 'integrations.metaConnect'), icon: app.configured ? 'edit' : 'plus', variant: 'primary', onClick: edit })),
        h('p', { class: 'muted' }, t('integrations.metaHelp')),
        app.configured ? h('p', { class: 'mono' }, t('integrations.metaApp', { id: app.app_id })) : null,
        // Open until the app is saved; afterwards the steps stay one click away.
        h('details', { class: 'steps', open: !app.configured }, h('summary', {}, t('integrations.metaSteps')),
          h('ol', { class: 'stack gap-2' },
            step('integrations.metaStep1', link(META_APPS, 'integrations.metaOpen')),
            step('integrations.metaStep2'),
            step('integrations.metaStep3', copyRow(app.redirect_url, t('integrations.metaRedirect'))),
            step('integrations.metaStep4', link(META_LOGIN_DOCS, 'integrations.metaGuide')),
            step('integrations.metaStep5', link(META_SIGNUP_DOCS, 'integrations.metaGuide')),
            step('integrations.metaStep6'))),
        app.configured ? field({ label: t('integrations.metaWebhook'), input: copyRow(app.webhook.url) }) : null,
        app.configured ? field({ label: t('integrations.metaWebhookToken'), input: copyRow(app.webhook.verify_token), help: t('integrations.metaWebhookHelp') }) : null,
        h('p', { class: 'help' }, t('integrations.metaReview')));
    }
    async function remove() {
      if (!await confirmDialog({ title: t('integrations.deleteTitle'), message: t('integrations.metaDelete'), danger: true, confirmLabel: t('delete') })) return;
      try {
        await api('DELETE', '/meta-app');
        app = await api('GET', '/meta-app'); show();
        if (root.isConnected) toast(t('integrations.deleted'));
      } catch (err) { if (root.isConnected) toast(errorMessage(err), 'danger'); }
    }
    function edit() {
      const digits = (value, required = false) => textInput({ class: 'mono', required, inputmode: 'numeric', pattern: '[0-9]+', maxlength: 32, autocomplete: 'off', spellcheck: 'false', value });
      const inputs = {
        app_id: digits(app.app_id, true),
        // A saved secret is never returned by the API: the locked box only shows a fixed mask and submits empty.
        app_secret: h('input', { type: 'password', class: 'mono', required: !app.configured, disabled: app.configured, placeholder: app.configured ? '••••••••••••' : null, maxlength: 2048, autocomplete: 'off', spellcheck: 'false' }),
        pages_config_id: digits(app.pages_config_id), whatsapp_config_id: digits(app.whatsapp_config_id),
      };
      const secretField = field({ label: t('integrations.metaSecret'), input: inputs.app_secret, help: t(app.configured ? 'integrations.metaSecretLocked' : 'integrations.metaSecretHelp') });
      if (app.configured) {
        const unlock = h('div', { class: 'row' }, button({ label: t('integrations.metaSecretChange'), onClick: () => {
          const input = inputs.app_secret;
          input.disabled = false; input.required = true; input.value = ''; input.removeAttribute('placeholder');
          secretField.querySelector('.help').textContent = t('integrations.metaSecretHelp');
          unlock.remove(); input.focus();
        } }));
        secretField.append(unlock);
      }
      const submit = button({ label: t('save'), variant: 'primary', type: 'submit' });
      let busy = false;
      const form = h('form', { class: 'stack gap-2', onsubmit: async event => {
        event.preventDefault();
        if (busy || !form.reportValidity()) return;
        busy = true; submit.disabled = true; form.setAttribute('aria-busy', 'true'); formError(form, null);
        try {
          app = await api('PUT', '/meta-app', Object.fromEntries(Object.entries(inputs).map(([k, el]) => [k, el.value.trim()])));
          dialog.close(); show();
          if (root.isConnected) toast(t(app.webhook_ok ? 'integrations.metaSaved' : 'integrations.metaWebhookFailed'), app.webhook_ok ? 'ok' : 'warn');
        } catch (err) {
          formError(form, err.code === 'meta_app_rejected' ? new Error(t('integrations.metaRejected'))
            : err.code === 'invalid_input' ? new Error(t('integrations.metaInvalid')) : err);
        } finally { busy = false; submit.disabled = false; form.removeAttribute('aria-busy'); }
      } },
      field({ label: t('integrations.metaAppId'), input: inputs.app_id, help: t('integrations.metaAppIdHelp') }),
      secretField,
      field({ label: t('integrations.metaPages'), input: inputs.pages_config_id, help: t('integrations.metaPagesHelp') }),
      field({ label: t('integrations.metaWhatsApp'), input: inputs.whatsapp_config_id, help: t('integrations.metaWhatsAppHelp') }),
      submit);
      const dialog = modal({ title: t(app.configured ? 'integrations.metaEdit' : 'integrations.metaConnect'), body: form,
        onClose: () => { inputs.app_secret.value = ''; }, actions: [button({ label: t('cancel'), onClick: () => dialog.close() })] });
    }
    show();
    return card(body);
  }

  render();
  mount(root, pageHeader(t('nav.integrations')),
    card(h('div', { class: 'stack gap-2' },
      h('div', { class: 'row gap-2' }, h('h2', { class: 'grow' }, t('integrations.dns')),
        button({ label: t('integrations.connectDNS'), icon: 'plus', variant: 'primary', onClick: () => connect('dns') })),
      h('p', { class: 'muted' }, t('integrations.dnsHelp')), dnsBody)),
    card(h('div', { class: 'stack gap-2' },
      h('div', { class: 'row gap-2' }, h('h2', { class: 'grow' }, t('integrations.helpdesk')),
        button({ label: t('integrations.connectHelpdesk'), icon: 'plus', variant: 'primary', onClick: () => connect('helpdesks') })),
      h('p', { class: 'muted' }, t('integrations.helpdeskHelp')), helpdeskBody, admin ? bundleForm() : null)),
    admin ? metaCard() : null);
  rows.helpdesks.filter(row => row.status === 'pending').forEach(row => activate(row, true));
  return root;
}
