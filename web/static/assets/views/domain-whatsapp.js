import { h, mount } from '../core/h.js';
import { t } from '../core/i18n.js';
import { api } from '../core/api.js';
import { button, field, textInput, select, card, copyButton, errorBox, modal, confirmDialog, toast, formError, submitForm } from '../core/ui.js';
import { helpdeskError } from './domain-helpdesk.js';
import { publicURL } from './domain-livechat.js';

const whatsAppPath = (view, id) => `${view.base}/whatsapp${id == null ? '' : `/${encodeURIComponent(id)}`}`;

function whatsAppError(err) {
  if (err?.code === 'whatsapp_missing') return { message: t('whatsapp.error.missing') };
  if (err?.code === 'whatsapp_rejected') return { message: t('whatsapp.error.rejected') };
  return helpdeskError(err);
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

// channelDialog connects a WhatsApp Cloud API number, or edits a connected one.
async function channelDialog(view, existing, notice, onSaved) {
  mount(notice);
  let ch = null;
  let helpdesks = [];
  try {
    if (existing) ch = await api('GET', whatsAppPath(view, existing.id));
    else helpdesks = (await api('GET', '/helpdesks')).filter(x => x.tenant_id === view.domain.tenant_id && x.status === 'ready').sort((a, b) => a.name.localeCompare(b.name));
  } catch (err) { mount(notice, errorBox(whatsAppError(err))); notice.firstChild?.focus(); return; }
  if (!existing && !helpdesks.length) {
    const dialog = modal({ title: t('whatsapp.connect'), body: h('p', {}, t('livechat.noHelpdesk')), actions: [button({ label: t('close'), onClick: () => dialog.close() })] });
    return;
  }

  const s = ch?.settings || { name: `WhatsApp ${view.domain.name}`, phone_number_id: '', waba_id: '' };
  const helpdesk = helpdesks.length > 1 ? select({ required: true, options: helpdesks.map(x => ({ value: String(x.id), label: x.name })) }) : null;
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
    button({ label: t(existing ? 'save' : 'whatsapp.connect'), variant: 'primary', type: 'submit' }));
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
  const dialog = modal({ title: existing ? t('whatsapp.edit.title', { name: existing.name }) : t('whatsapp.connect'), body: form,
    actions: [button({ label: t('cancel'), onClick: () => dialog.close() })] });
}

// whatsAppSection lists the domain's WhatsApp numbers (official Cloud API,
// entered by hand) and connects new ones.
export function whatsAppSection(view, mine, notice) {
  const list = h('div', {});
  const reload = () => view.show();
  const node = h('section', { class: 'stack gap-1' },
    h('h2', {}, t('whatsapp.title')),
    h('p', { class: 'muted' }, t('whatsapp.intro')),
    card(list, button({ label: t('whatsapp.connect'), icon: 'plus', variant: 'primary', onClick: () => channelDialog(view, null, notice, reload) })));

  async function showWebhook(ch) {
    mount(notice);
    try { webhookDialog(await api('GET', whatsAppPath(view, ch.id))); }
    catch (err) { mount(notice, errorBox(whatsAppError(err))); notice.firstChild?.focus(); }
  }
  async function remove(ch) {
    const ok = await confirmDialog({ title: t('whatsapp.delete.title', { name: ch.name }), message: t('whatsapp.delete.message'), confirmLabel: t('delete'), danger: true });
    if (!ok) return;
    mount(notice);
    try {
      await api('DELETE', whatsAppPath(view, ch.id));
      toast(t('whatsapp.deleted', { name: ch.name }));
      reload();
    } catch (err) { mount(notice, errorBox(whatsAppError(err))); notice.firstChild?.focus(); }
  }

  api('GET', whatsAppPath(view)).then(channels => {
    if (mine !== view.current() || !channels.length) return;
    channels.sort((a, b) => a.name.localeCompare(b.name));
    mount(list, h('ul', { class: 'stack gap-1' }, channels.map(ch => h('li', { class: 'row gap-1' },
      h('span', { class: 'grow' }, ch.name),
      button({ label: t('whatsapp.webhook'), icon: 'link', variant: 'ghost', ariaLabel: t('whatsapp.webhook.title', { name: ch.name }), onClick: () => showWebhook(ch) }),
      button({ icon: 'edit', variant: 'ghost', ariaLabel: t('whatsapp.edit.title', { name: ch.name }), onClick: () => channelDialog(view, ch, notice, reload) }),
      button({ icon: 'trash', variant: 'ghost', ariaLabel: t('whatsapp.delete.title', { name: ch.name }), onClick: () => remove(ch) })))));
  }).catch(err => { if (mine === view.current()) mount(list, errorBox(err)); });

  return { node };
}
