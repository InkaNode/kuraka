import { h, mount } from '../core/h.js';
import { t, formatDate } from '../core/i18n.js';
import { api } from '../core/api.js';
import { button, field, textInput, card, badge, errorBox, modal, confirmDialog, toast, submitForm, formError } from '../core/ui.js';
import { helpdeskError, channelSettingsNotice, showChannelSettings } from './domain-helpdesk.js';
import { readyHelpdesks, noHelpdeskDialog, helpdeskSelect } from './domain-whatsapp.js';
import { rizamoError } from './domain-social.js';

const NETWORKS = ['instagram', 'facebook', 'tiktok', 'youtube', 'linkedin', 'threads', 'bluesky', 'telegram', 'google'];
const STATUS_KIND = { connected: 'ok', expiring: 'warn', disconnected: 'danger', missing: 'danger', unknown: 'neutral' };
const INBOX_KIND = { active: 'ok', provisioning: 'warn', disabled: 'neutral' };
const ERRORS = ['account_disconnected', 'account_inactive', 'capability_missing', 'rizamo_connect_off', 'conflict', 'not_found'];

const path = (view, rest = '') => `${view.base}/social${rest}`;
const networkName = network => NETWORKS.includes(network) ? t(`socialInbox.network.${network}`) : network;
const accountName = a => a.name || a.username || a.id;

function inboxError(err) {
  if (ERRORS.includes(err?.code)) return { message: t(`socialInbox.error.${err.code}`) };
  return rizamoError(helpdeskError(err));
}

// leave asks Rizamo for a login link and goes there; only a web address opens.
async function leave(view, body) {
  const { url } = await api('POST', path(view, '/connect'), { ...body, target: 'inboxes' });
  if (!['https:', 'http:'].includes(new URL(url).protocol)) throw { code: 'rizamo_error' };
  location.assign(url);
}

// connectDialog starts a login on one network. Rizamo may bill each account
// that connects, so the dialog says so.
function connectDialog(view) {
  const problem = h('div', {});
  const buttons = NETWORKS.map(network => button({ label: networkName(network), icon: 'link', onClick: async () => {
    buttons.forEach(b => { b.disabled = true; });
    mount(problem);
    try { await leave(view, { network }); }
    catch (err) {
      buttons.forEach(b => { b.disabled = false; });
      if (dialog.el.isConnected) { mount(problem, errorBox(inboxError(err))); problem.firstChild.focus(); }
    }
  } }));
  const body = h('div', { class: 'stack gap-2' },
    h('p', {}, t('socialInbox.connect.help')),
    h('p', { class: 'help' }, t('socialInbox.connect.billing')),
    h('p', { class: 'help' }, t('socialInbox.connect.instagram')),
    problem,
    h('div', { class: 'row gap-1' }, buttons));
  const dialog = modal({ title: t('socialInbox.connect'), body, actions: [button({ label: t('cancel'), onClick: () => dialog.close() })] });
}

// addDialog creates the inbox of one kind of an account in a helpdesk.
async function addDialog(view, notice, account, kind, onDone) {
  const mine = view.current();
  mount(notice);
  let helpdesks;
  try { helpdesks = await readyHelpdesks(view); }
  catch (err) { if (mine === view.current()) { mount(notice, errorBox(inboxError(err))); notice.firstChild?.focus(); } return; }
  if (mine !== view.current()) return;
  if (!helpdesks.length) { noHelpdeskDialog(t('socialInbox.add')); return; }

  const helpdesk = helpdeskSelect(helpdesks);
  const name = textInput({ required: true, maxlength: 128,
    value: Array.from(`${networkName(account.network)} ${accountName(account)} · ${t(`socialInbox.kind.${kind}`)}`).slice(0, 128).join('') });
  const problem = h('div', {});
  showChannelSettings(view, helpdesks, helpdesk, problem);
  const form = h('form', { class: 'stack gap-2' },
    h('p', { class: 'muted' }, t(`socialInbox.kind.${kind}.help`)),
    helpdesk ? field({ label: t('helpdesk.select'), input: helpdesk }) : null,
    field({ label: t('socialInbox.name'), input: name }),
    problem,
    h('div', { class: 'row gap-1' }, button({ label: t('socialInbox.create'), variant: 'primary', type: 'submit' })));
  const dialog = modal({ title: t('socialInbox.add.title', { kind: t(`socialInbox.kind.${kind}`), name: accountName(account) }), body: form,
    actions: [button({ label: t('cancel'), onClick: () => dialog.close() })] });
  submitForm(form, async () => {
    mount(problem);
    const inbox = await api('POST', path(view, '/inboxes'), { account_id: account.id, kind, name: name.value.trim(),
      helpdesk_id: Number(helpdesk?.value ?? helpdesks[0].id) });
    dialog.close();
    toast(t('socialInbox.created', { name: inbox.name }));
    onDone();
  }, { onError: err => {
    if (err?.code === 'helpdesk_channel_settings') { mount(problem, channelSettingsNotice(view, err.params)); problem.firstChild.focus(); return; }
    formError(form, inboxError(err));
  } });
}

// socialInboxesSection lists the domain's comments, reviews and Bluesky
// messages inboxes by account, and the inboxes still possible.
export function socialInboxesSection(view, mine, notice) {
  const list = h('div', { 'aria-live': 'polite' });
  const actions = h('div', {});
  const reload = () => view.show();
  const node = h('section', { class: 'stack gap-1' },
    h('h2', { tabindex: -1 }, t('socialInbox.title')),
    h('p', { class: 'muted' }, t('socialInbox.intro')),
    h('p', { class: 'muted' }, t('socialInbox.limits')),
    card(h('div', { class: 'stack gap-2' }, list, actions)));

  async function remove(account, inbox) {
    const ok = await confirmDialog({ title: t('socialInbox.delete.title', { name: inbox.name }), message: t('socialInbox.delete.message'),
      confirmLabel: t('socialInbox.delete'), danger: true });
    if (!ok) return;
    mount(notice);
    try {
      await api('DELETE', path(view, `/inboxes/${encodeURIComponent(inbox.id)}`));
      toast(t('socialInbox.deleted', { name: inbox.name }));
      reload();
    } catch (err) { mount(notice, errorBox(inboxError(err))); notice.firstChild?.focus(); }
  }

  function rename(inbox) {
    const name = textInput({ required: true, maxlength: 128, value: inbox.name });
    const form = h('form', { class: 'stack gap-2' },
      field({ label: t('socialInbox.name'), input: name }),
      h('div', { class: 'row gap-1' }, button({ label: t('save'), variant: 'primary', type: 'submit' })));
    const dialog = modal({ title: t('socialInbox.rename.title', { name: inbox.name }), body: form,
      actions: [button({ label: t('cancel'), onClick: () => dialog.close() })] });
    submitForm(form, async () => {
      const out = await api('PUT', path(view, `/inboxes/${encodeURIComponent(inbox.id)}`), { name: name.value.trim() });
      dialog.close();
      toast(t('socialInbox.renamed', { name: out.name }));
      reload();
    }, { onError: err => formError(form, inboxError(err)) });
  }

  async function reconnect(account, trigger) {
    trigger.disabled = true;
    mount(notice);
    try { await leave(view, { account_id: account.id }); }
    catch (err) { trigger.disabled = false; mount(notice, errorBox(inboxError(err))); notice.firstChild?.focus(); }
  }

  function item(a) {
    const label = `${networkName(a.network)} ${accountName(a)}`;
    const notes = [];
    if (a.status === 'expiring' && a.reconnect_by) notes.push(t('socialInbox.reconnectBy', { date: formatDate(a.reconnect_by) }));
    if (a.status === 'disconnected') notes.push(t('socialInbox.disconnected'));
    if (a.billing && a.billing !== 'active') notes.push(t('socialInbox.billing'));
    if (a.bot_replies) notes.push(t('socialInbox.bot'));
    if (a.messages_off) notes.push(t('socialInbox.messagesOff'));
    if (a.meta_inbox) notes.push(t('socialInbox.metaInbox', { name: a.meta_inbox.name }));
    if (a.profile_id) notes.push(t('social.profile', { name: a.profile_name || a.profile_id }) + (a.tenant_profile ? ` (${t('social.profile.own')})` : ''));
    let again = null;
    if (a.can_reconnect && (a.status === 'expiring' || a.status === 'disconnected')) {
      again = button({ label: t('socialInbox.reconnect'), icon: 'refresh', ariaLabel: `${t('socialInbox.reconnect')}: ${label}`, onClick: () => reconnect(a, again) });
    }
    const inboxes = a.inboxes.map(inbox => h('li', { class: 'row gap-1' },
      h('span', { class: 'channel-name row gap-1' }, badge(t(`socialInbox.kind.${inbox.kind}`)), h('span', {}, inbox.name),
        badge(t(`socialInbox.inbox.${inbox.status}`), INBOX_KIND[inbox.status])),
      inbox.status === 'active'
        ? button({ label: t('socialInbox.rename'), icon: 'edit', variant: 'ghost', ariaLabel: `${t('socialInbox.rename')}: ${inbox.name}`, onClick: () => rename(inbox) })
        : null,
      button({ label: t('socialInbox.delete'), icon: 'x', variant: 'ghost', ariaLabel: `${t('socialInbox.delete')}: ${inbox.name}`, onClick: () => remove(a, inbox) })));
    const kinds = a.kinds.filter(k => k.reason !== 'exists').map(k => k.available
      ? button({ label: t('socialInbox.addKind', { kind: t(`socialInbox.kind.${k.kind}`) }), icon: 'plus',
        ariaLabel: `${t('socialInbox.addKind', { kind: t(`socialInbox.kind.${k.kind}`) })}: ${label}`, onClick: () => addDialog(view, notice, a, k.kind, reload) })
      : h('span', { class: 'help' }, t(`socialInbox.reason.${k.reason}`, { kind: t(`socialInbox.kind.${k.kind}`) })));
    return h('li', { class: 'stack gap-1' },
      h('div', { class: 'row gap-1' },
        h('span', { class: 'channel-name row gap-1' }, badge(networkName(a.network)), h('strong', {}, accountName(a)),
          a.username && a.username !== accountName(a) ? h('span', { class: 'muted' }, a.username) : null,
          STATUS_KIND[a.status] ? badge(t(`social.status.${a.status}`), STATUS_KIND[a.status]) : null),
        again),
      notes.map(note => h('span', { class: 'help' }, note)),
      inboxes.length ? h('ul', { class: 'channel-list stack gap-1' }, inboxes) : null,
      kinds.length ? h('div', { class: 'row gap-1' }, kinds) : null);
  }

  api('GET', path(view, '/inboxes')).then(({ can_connect: canConnect, accounts }) => {
    if (mine !== view.current()) return;
    accounts.sort((a, b) => b.inboxes.length - a.inboxes.length || accountName(a).localeCompare(accountName(b)));
    mount(list, accounts.length ? h('ul', { class: 'channel-list stack gap-2' }, accounts.map(item)) : h('p', { class: 'muted' }, t('socialInbox.none')));
    mount(actions, canConnect
      ? h('div', {}, button({ label: t('socialInbox.connect'), icon: 'plus', variant: 'primary', onClick: () => connectDialog(view) }))
      : h('p', { class: 'help' }, t('socialInbox.connectOff')));
    if (view.socialReturn === 'inboxes' && !view.cache.socialInboxesReturned) {
      view.cache.socialInboxesReturned = true;
      toast(t('socialInbox.returned'));
      node.firstChild.focus();
    }
  }).catch(err => {
    if (mine !== view.current()) return;
    if (err?.code !== 'rizamo_not_configured') { mount(list, errorBox(inboxError(err))); return; }
    mount(list, view.me.role === 'superadmin'
      ? h('p', {}, `${t('social.notConfigured.admin')} `, h('a', { href: '#/integrations' }, t('social.notConfigured.link')))
      : h('p', {}, t('social.notConfigured')));
  });

  return { node };
}
