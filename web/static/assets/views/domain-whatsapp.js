import { h, mount } from '../core/h.js';
import { t } from '../core/i18n.js';
import { api } from '../core/api.js';
import { button, field, textInput, select, card, copyButton, errorBox, modal, confirmDialog, toast, formError, submitForm, badge } from '../core/ui.js';
import { helpdeskError, channelSettingsNotice, showChannelSettings } from './domain-helpdesk.js';
import { publicURL } from './domain-livechat.js';

const PAIRING_POLL_MS = 2000;
const STATUS_KIND = { connected: 'ok', connecting: 'warn', pairing: 'warn', logged_out: 'danger' };

const whatsAppPath = (view, id) => `${view.base}/whatsapp${id == null ? '' : `/${encodeURIComponent(id)}`}`;

function whatsAppError(err) {
  if (err?.code === 'whatsapp_missing') return { message: t('whatsapp.error.missing') };
  if (err?.code === 'whatsapp_rejected') return { message: t('whatsapp.error.rejected') };
  return helpdeskError(err);
}

// QR channels have no Meta details: a rejection means the helpdesk does not
// send its WhatsApp calls to Kuraka (LIBREDESK_WHATSAPP__API_URL).
function qrError(err) {
  if (err?.code === 'whatsapp_rejected') return { message: t('whatsapp.qr.error.rejected') };
  if (err?.code === 'whatsapp_qr_unavailable') return { message: t('whatsapp.qr.error.unavailable') };
  return whatsAppError(err);
}

function readonly(value) {
  return h('div', { class: 'row gap-1' }, textInput({ class: 'mono grow', readonly: true, value, spellcheck: 'false' }), copyButton(value));
}

// webhookDialog shows what Meta's webhook setup asks for on the channel.
function webhookDialog(ch) {
  const body = publicURL(ch.webhook.url)
    ? [
      h('ol', { class: 'stack gap-1' }, ['step1', 'step2', 'step3', 'step4'].map(step => h('li', {}, t(`whatsapp.webhook.${step}`)))),
      field({ label: t('whatsapp.webhook.url'), input: readonly(ch.webhook.url) }),
      field({ label: t('whatsapp.webhook.token'), input: readonly(ch.webhook.verify_token) }),
    ]
    : errorBox({ message: t('whatsapp.webhook.private', { url: ch.webhook.url }) });
  const dialog = modal({ title: t('whatsapp.webhook.title', { name: ch.name }), body, actions: [button({ label: t('close'), onClick: () => dialog.close() })] });
}

function showError(notice, error) {
  mount(notice, errorBox(error));
  notice.firstChild?.focus();
}

// readyHelpdesks lists the helpdesks a new number can use.
export async function readyHelpdesks(view) {
  return (await api('GET', '/helpdesks')).filter(x => x.tenant_id === view.domain.tenant_id && x.status === 'ready').sort((a, b) => a.name.localeCompare(b.name));
}

export function noHelpdeskDialog(title = t('whatsapp.connect')) {
  const dialog = modal({ title, body: h('p', {}, t('livechat.noHelpdesk')), actions: [button({ label: t('close'), onClick: () => dialog.close() })] });
}

export const helpdeskSelect = helpdesks => helpdesks.length > 1 ? select({ required: true, options: helpdesks.map(x => ({ value: String(x.id), label: x.name })) }) : null;

// connectDialog creates a QR channel, then shows its code.
async function connectDialog(view, notice, onDone) {
  mount(notice);
  let helpdesks;
  try { helpdesks = await readyHelpdesks(view); }
  catch (err) { showError(notice, whatsAppError(err)); return; }
  if (!helpdesks.length) { noHelpdeskDialog(); return; }

  const helpdesk = helpdeskSelect(helpdesks);
  const problem = h('div', {});
  showChannelSettings(view, helpdesks, helpdesk, problem);
  const name = textInput({ required: true, maxlength: 128, autocomplete: 'off', value: `WhatsApp ${view.domain.name}` });
  const form = h('form', { class: 'stack gap-2' },
    h('p', {}, t('whatsapp.qr.dialog.intro')),
    helpdesk ? field({ label: t('helpdesk.select'), input: helpdesk }) : null,
    problem,
    field({ label: t('livechat.name'), input: name, help: t('whatsapp.name.help') }),
    button({ label: t('whatsapp.qr.show'), variant: 'primary', type: 'submit' }));
  submitForm(form, async () => {
    mount(problem);
    name.removeAttribute('aria-invalid');
    const result = await api('POST', `${whatsAppPath(view)}/qr`, { name: name.value.trim(), helpdesk_id: Number(helpdesk?.value ?? helpdesks[0].id) });
    // Closed while creating: the channel exists, so only refresh the list.
    if (!dialog.el.isConnected) { onDone(); return; }
    dialog.close();
    pairingDialog(view, result, async () => result, onDone);
  }, { lock: [helpdesk], onError: err => {
    if (err?.code === 'helpdesk_channel_settings') {
      const box = channelSettingsNotice(view, err.params);
      mount(problem, box);
      box.focus();
      return;
    }
    if (err?.code !== 'invalid_input' || err.message !== 'Invalid name') { formError(form, qrError(err)); return; }
    formError(form, { message: t('whatsapp.invalid.name') });
    name.setAttribute('aria-invalid', 'true');
    name.focus();
  } });
  const dialog = modal({ title: t('whatsapp.connect'), body: form, actions: [button({ label: t('cancel'), onClick: () => dialog.close() })] });
}

// pairingDialog shows a channel's QR code and polls its pairing until it
// connects or the dialog closes. first returns the state to start from.
function pairingDialog(view, ch, first, onDone) {
  const path = whatsAppPath(view, ch.id);
  const mine = view.current();
  let timer;
  let closed = false;
  let failures = 0;
  const steps = h('ol', { class: 'stack gap-1' }, ['step1', 'step2', 'step3', 'step4'].map(step => h('li', {}, t(`whatsapp.qr.${step}`))));
  const image = h('img', { class: 'qr-code', alt: t('whatsapp.qr.alt'), width: 264, height: 264, hidden: true });
  const status = h('p', { role: 'status', 'aria-live': 'polite', tabindex: -1 });
  const problem = h('div', {});
  const again = button({ label: t('whatsapp.qr.again'), icon: 'refresh', variant: 'primary', onClick: () => {
    status.focus();
    start(() => api('POST', `${path}/reconnect`));
  } });
  const retry = h('div', { hidden: true }, again);
  const dialog = modal({ title: t('whatsapp.qr.title', { name: ch.name }), body: [steps, image, status, problem, retry],
    actions: [button({ label: t('close'), onClick: () => dialog.close() })],
    onClose: () => { closed = true; clearTimeout(timer); onDone(); } });

  // Only changes are written, so screen readers hear each status once.
  function say(key) { if (status.textContent !== t(key)) status.textContent = t(key); }
  function stop(key) {
    steps.hidden = true;
    image.hidden = true;
    say(key);
    retry.hidden = false;
    again.focus();
  }
  function update(state) {
    if (state.status === 'connected') {
      dialog.close();
      toast(t('whatsapp.created', { name: ch.name }));
      return;
    }
    if (state.status === 'logged_out') { stop('whatsapp.qr.expired'); return; }
    const scanning = state.status === 'pairing';
    if (state.qr_image && image.getAttribute('src') !== state.qr_image) image.setAttribute('src', state.qr_image);
    const ready = scanning && Boolean(state.qr_image);
    steps.hidden = !scanning;
    image.hidden = !ready;
    say(ready ? 'whatsapp.qr.waiting' : scanning ? 'whatsapp.qr.preparing' : 'whatsapp.qr.connecting');
    timer = setTimeout(poll, PAIRING_POLL_MS);
  }
  async function run(request, polling) {
    try {
      const state = await request();
      if (closed) return;
      failures = 0;
      update(state);
    } catch (err) {
      if (closed) return;
      // One or two failed polls are a network blip.
      if (polling && ++failures < 3) { timer = setTimeout(poll, PAIRING_POLL_MS); return; }
      mount(problem, errorBox(qrError(err)));
      stop('whatsapp.qr.failed');
    }
  }
  function poll() {
    if (mine === view.current()) run(() => api('GET', `${path}/pairing`), true);
  }
  function start(request) {
    failures = 0;
    mount(problem);
    retry.hidden = true;
    image.hidden = true;
    image.removeAttribute('src');
    say('whatsapp.qr.preparing');
    run(request, false);
  }
  start(first);
}

// channelDialog connects a WhatsApp Cloud API number, or edits a connected one.
async function channelDialog(view, existing, notice, onSaved) {
  mount(notice);
  let ch = null;
  let helpdesks = [];
  try {
    if (existing) ch = await api('GET', whatsAppPath(view, existing.id));
    else helpdesks = await readyHelpdesks(view);
  } catch (err) { showError(notice, whatsAppError(err)); return; }
  if (!existing && !helpdesks.length) { noHelpdeskDialog(); return; }

  const s = ch?.settings || { name: `WhatsApp ${view.domain.name}`, phone_number_id: '', waba_id: '' };
  const helpdesk = helpdeskSelect(helpdesks);
  const idInput = value => textInput({ class: 'mono', required: true, inputmode: 'numeric', pattern: '[0-9]+', maxlength: 32, autocomplete: 'off', spellcheck: 'false', value });
  const secretInput = () => h('input', { type: 'password', class: 'mono', required: !existing, maxlength: 2048, autocomplete: 'off', spellcheck: 'false' });
  const inputs = {
    name: textInput({ required: true, maxlength: 128, autocomplete: 'off', value: s.name }),
    phone_number_id: idInput(s.phone_number_id),
    waba_id: idInput(s.waba_id),
    access_token: secretInput(),
    app_secret: secretInput(),
  };
  const keep = existing ? ` ${t('whatsapp.secret.keep')}` : '';
  const form = h('form', { class: 'stack gap-2' },
    h('p', {}, t('whatsapp.dialog.intro')),
    helpdesk ? field({ label: t('helpdesk.select'), input: helpdesk }) : null,
    field({ label: t('livechat.name'), input: inputs.name, help: t('whatsapp.name.help') }),
    field({ label: t('whatsapp.phone'), input: inputs.phone_number_id, help: t('whatsapp.phone.help') }),
    field({ label: t('whatsapp.waba'), input: inputs.waba_id, help: t('whatsapp.waba.help') }),
    field({ label: t('whatsapp.token'), input: inputs.access_token, help: t('whatsapp.token.help') + keep }),
    field({ label: t('whatsapp.secret'), input: inputs.app_secret, help: t('whatsapp.secret.help') + keep }),
    button({ label: t(existing ? 'save' : 'whatsapp.official.connect'), variant: 'primary', type: 'submit' }));
  submitForm(form, async () => {
    for (const el of form.querySelectorAll('[aria-invalid]')) el.removeAttribute('aria-invalid');
    const values = Object.fromEntries(Object.entries(inputs).map(([k, el]) => [k, el.value.trim()]));
    const result = existing
      ? await api('PUT', whatsAppPath(view, existing.id), values)
      : await api('POST', whatsAppPath(view), { ...values, helpdesk_id: Number(helpdesk?.value ?? helpdesks[0].id) });
    dialog.close();
    toast(t(existing ? 'whatsapp.updated' : 'whatsapp.created', { name: result.name }));
    onSaved();
    if (!existing) webhookDialog(result);
  }, { onError: err => {
    const key = err?.code === 'invalid_input' ? /^Invalid (\w+)$/.exec(err.message || '')?.[1] : null;
    if (!inputs[key]) { formError(form, whatsAppError(err)); return; }
    formError(form, { message: t(`whatsapp.invalid.${key}`) });
    inputs[key].setAttribute('aria-invalid', 'true');
    inputs[key].focus();
  } });
  const dialog = modal({ title: existing ? t('whatsapp.edit.title', { name: existing.name }) : t('whatsapp.official.connect'), body: form,
    actions: [button({ label: t('cancel'), onClick: () => dialog.close() })] });
}

// whatsAppSection lists the domain's WhatsApp numbers and connects new ones: by
// QR code, or through the official Cloud API entered by hand.
export function whatsAppSection(view, mine, notice) {
  const list = h('div', {});
  const reload = () => view.show();
  const node = h('section', { class: 'stack gap-1' },
    h('h2', {}, t('whatsapp.title')),
    h('p', { class: 'muted' }, t('whatsapp.intro')),
    h('p', { class: 'muted' }, t('whatsapp.intro.unofficial')),
    card(h('div', { class: 'stack gap-2' }, list,
      h('div', {}, button({ label: t('whatsapp.connect'), icon: 'plus', variant: 'primary', onClick: () => connectDialog(view, notice, reload) })))),
    h('details', { class: 'advanced' },
      h('summary', {}, t('whatsapp.official')),
      h('div', { class: 'stack gap-1' },
        h('p', { class: 'muted' }, t('whatsapp.official.help')),
        h('div', {}, button({ label: t('whatsapp.official.connect'), onClick: () => channelDialog(view, null, notice, reload) })))));

  async function showWebhook(ch) {
    mount(notice);
    try { webhookDialog(await api('GET', whatsAppPath(view, ch.id))); }
    catch (err) { showError(notice, whatsAppError(err)); }
  }
  async function disconnect(ch) {
    const ok = await confirmDialog({ title: t('whatsapp.disconnect.title', { name: ch.name }), message: t('whatsapp.disconnect.message'), confirmLabel: t('whatsapp.disconnect'), danger: true });
    if (!ok) return;
    mount(notice);
    try {
      await api('POST', `${whatsAppPath(view, ch.id)}/disconnect`);
      toast(t('whatsapp.disconnected', { name: ch.name }));
      reload();
    } catch (err) { showError(notice, qrError(err)); }
  }
  async function remove(ch) {
    const ok = await confirmDialog({ title: t('whatsapp.delete.title', { name: ch.name }), message: t(ch.kind === 'qr' ? 'whatsapp.qr.delete.message' : 'whatsapp.delete.message'), confirmLabel: t('delete'), danger: true });
    if (!ok) return;
    mount(notice);
    try {
      await api('DELETE', whatsAppPath(view, ch.id));
      toast(t('whatsapp.deleted', { name: ch.name }));
      reload();
    } catch (err) { showError(notice, whatsAppError(err)); }
  }
  const pair = (ch, method, step) => pairingDialog(view, ch, () => api(method, `${whatsAppPath(view, ch.id)}/${step}`), reload);
  const textAction = (ch, key, icon, onClick) => button({ label: t(key), icon, variant: 'ghost', ariaLabel: `${t(key)}: ${ch.name}`, onClick });
  function actions(ch) {
    if (ch.kind !== 'qr') {
      return [
        button({ label: t('whatsapp.webhook'), icon: 'link', variant: 'ghost', ariaLabel: t('whatsapp.webhook.title', { name: ch.name }), onClick: () => showWebhook(ch) }),
        button({ icon: 'edit', variant: 'ghost', ariaLabel: t('whatsapp.edit.title', { name: ch.name }), onClick: () => channelDialog(view, ch, notice, reload) }),
      ];
    }
    if (ch.status === 'logged_out') return [textAction(ch, 'whatsapp.reconnect', 'refresh', () => pair(ch, 'POST', 'reconnect'))];
    return [
      ch.status === 'pairing' ? textAction(ch, 'whatsapp.qr.show', 'link', () => pair(ch, 'GET', 'pairing')) : null,
      textAction(ch, 'whatsapp.disconnect', 'x', () => disconnect(ch)),
    ];
  }

  api('GET', whatsAppPath(view)).then(channels => {
    if (mine !== view.current() || !channels.length) return;
    channels.sort((a, b) => a.name.localeCompare(b.name));
    mount(list, h('ul', { class: 'channel-list stack gap-1' }, channels.map(ch => h('li', { class: 'row gap-1' },
      h('span', { class: 'channel-name row gap-1' }, h('span', {}, ch.name),
        STATUS_KIND[ch.status] ? badge(t(`whatsapp.status.${ch.status}`), STATUS_KIND[ch.status]) : null),
      actions(ch),
      button({ icon: 'trash', variant: 'ghost', ariaLabel: t('whatsapp.delete.title', { name: ch.name }), onClick: () => remove(ch) })))));
  }).catch(err => { if (mine === view.current()) mount(list, errorBox(err)); });

  return { node };
}
