import { h, mount } from '../core/h.js';
import { t } from '../core/i18n.js';
import { api } from '../core/api.js';
import { button, field, card, badge, errorBox, modal, confirmDialog, toast } from '../core/ui.js';
import { helpdeskError, channelSettingsNotice, showChannelSettings } from './domain-helpdesk.js';
import { readyHelpdesks, noHelpdeskDialog, helpdeskSelect } from './domain-whatsapp.js';

const STATUS_KIND = { connected: 'ok', expiring: 'warn', disconnected: 'danger', missing: 'danger', unknown: 'neutral' };
const NETWORKS = ['instagram', 'facebook'];

const socialPath = (view, rest = '') => `${view.base}/social${rest}`;
const networkName = network => NETWORKS.includes(network) ? t(`social.network.${network}`) : network;
const accountName = a => a.account_name || a.name || a.username || a.id;

export function rizamoError(err) {
  if (err?.code === 'rizamo_not_configured') return { message: t('social.error.notConfigured') };
  if (err?.code === 'rizamo_error') {
    const detail = err.params?.detail;
    return { message: detail ? t('social.error.rizamoDetail', { detail }) : t('social.error.rizamo') };
  }
  return err;
}

function socialError(err) {
  if (err?.code === 'rizamo_no_messages') return { message: t('social.error.noMessages') };
  if (err?.code === 'conflict') return { message: t('social.error.conflict') };
  if (err?.code === 'not_found') return { message: t('social.error.notFound') };
  return rizamoError(helpdeskError(err));
}

function showError(notice, err) {
  mount(notice, errorBox(socialError(err)));
  notice.firstChild?.focus();
}

// connectDialog links an account Rizamo already has, or leaves for Rizamo to
// connect a new one.
async function connectDialog(view, notice, onDone) {
  const mine = view.current();
  mount(notice);
  let helpdesks;
  try { helpdesks = await readyHelpdesks(view); }
  catch (err) { if (mine === view.current()) showError(notice, err); return; }
  if (mine !== view.current()) return;
  if (!helpdesks.length) { noHelpdeskDialog(t('social.connect')); return; }

  const helpdesk = helpdeskSelect(helpdesks);
  const status = h('p', { role: 'status', 'aria-live': 'polite' }, t('social.accounts.loading'));
  const list = h('ul', { class: 'channel-list stack gap-2' });
  const problem = h('div', {});
  showChannelSettings(view, helpdesks, helpdesk, problem);
  let busy = false;
  const body = h('div', { class: 'stack gap-2' },
    helpdesk ? field({ label: t('helpdesk.select'), input: helpdesk }) : null,
    problem,
    h('h3', {}, t('social.accounts.title')), status, list,
    h('h3', {}, t('social.new.title')),
    h('p', { class: 'muted' }, t('social.new.help')),
    h('div', { class: 'row gap-1' }, NETWORKS.map(network => button({ label: t(`social.new.${network}`), icon: 'link', onClick: () => leave(network) }))));
  const dialog = modal({ title: t('social.connect'), body, actions: [button({ label: t('cancel'), onClick: () => dialog.close() })] });

  // run does one request at a time, with the dialog's controls locked.
  async function run(fn) {
    if (busy) return;
    busy = true;
    const controls = [...body.querySelectorAll('button, select')];
    controls.forEach(el => { el.disabled = true; });
    body.setAttribute('aria-busy', 'true');
    mount(problem);
    try { await fn(); }
    catch (err) {
      if (dialog.el.isConnected) {
        mount(problem, err?.code === 'helpdesk_channel_settings' ? channelSettingsNotice(view, err.params) : errorBox(socialError(err)));
        problem.firstChild.focus();
      }
    } finally {
      busy = false;
      controls.forEach(el => { el.disabled = false; });
      body.removeAttribute('aria-busy');
    }
  }
  function leave(network) {
    run(async () => {
      const { url } = await api('POST', socialPath(view, '/connect'), { network });
      if (!dialog.el.isConnected) return;
      // Only a web address may be opened.
      if (!['https:', 'http:'].includes(new URL(url).protocol)) throw { code: 'rizamo_error' };
      location.assign(url);
    });
  }
  function use(account) {
    run(async () => {
      const name = Array.from(`${networkName(account.network)} ${accountName(account)}`).slice(0, 128).join('').trim();
      const result = await api('POST', socialPath(view), { account_id: account.id, helpdesk_id: Number(helpdesk?.value ?? helpdesks[0].id), name });
      // Closed while linking: the inbox exists, so the list still refreshes.
      dialog.close();
      toast(t('social.linked', { name: result.name }));
      onDone();
    });
  }
  function item(a) {
    const label = `${networkName(a.network)} ${accountName(a)}`;
    return h('li', { class: 'row gap-1' },
      h('div', { class: 'channel-name stack' },
        h('span', { class: 'row gap-1' }, badge(networkName(a.network)), h('span', {}, accountName(a)),
          a.username && a.username !== accountName(a) ? h('span', { class: 'muted' }, a.username) : null),
        // Only a superadmin gets profiles: another client's account must show.
        a.profile_id ? h('span', { class: 'help' }, t('social.profile', { name: a.profile_name || a.profile_id }),
          a.tenant_profile ? ` (${t('social.profile.own')})` : '') : null,
        a.can_message ? null : h('span', { class: 'help' }, t('social.noMessages')),
        a.billing && a.billing !== 'active' ? h('span', { class: 'help' }, t('social.inactive')) : null),
      a.can_message ? button({ label: t('social.use'), ariaLabel: `${t('social.use')}: ${label}`, onClick: () => use(a) }) : null);
  }

  try {
    const accounts = await api('GET', socialPath(view, '/accounts'));
    if (!dialog.el.isConnected) return;
    accounts.sort((a, b) => Number(Boolean(b.tenant_profile)) - Number(Boolean(a.tenant_profile)) || accountName(a).localeCompare(accountName(b)));
    mount(list, accounts.map(item));
    // A connection started meanwhile keeps the new buttons locked too.
    if (busy) list.querySelectorAll('button').forEach(el => { el.disabled = true; });
    status.textContent = accounts.length ? t('social.accounts.found', { n: accounts.length }) : t('social.accounts.none');
  } catch (err) {
    if (!dialog.el.isConnected) return;
    status.textContent = t('social.accounts.failed');
    mount(problem, errorBox(socialError(err)));
  }
}

// socialSection lists the domain's linked Instagram and Facebook accounts and
// connects new ones through Rizamo.
export function socialSection(view, mine, notice) {
  const list = h('div', {});
  const actions = h('div', { 'aria-live': 'polite' });
  const reload = () => view.show();
  const node = h('section', { class: 'stack gap-1' },
    h('h2', {}, t('social.title')),
    h('p', { class: 'muted' }, t('social.intro')),
    h('p', { class: 'muted' }, t('social.limits.text')),
    h('p', { class: 'muted' }, t('social.limits.window')),
    card(h('div', { class: 'stack gap-2' }, list, actions)));

  async function unlink(ch) {
    const ok = await confirmDialog({ title: t('social.unlink.title', { name: accountName(ch) }), message: t('social.unlink.message'), confirmLabel: t('social.unlink'), danger: true });
    if (!ok) return;
    mount(notice);
    try {
      await api('DELETE', socialPath(view, `/${encodeURIComponent(ch.id)}`));
      toast(t('social.unlinked', { name: accountName(ch) }));
      reload();
    } catch (err) { showError(notice, err); }
  }

  api('GET', socialPath(view)).then(channels => {
    if (mine !== view.current() || !channels.length) return;
    channels.sort((a, b) => accountName(a).localeCompare(accountName(b)));
    mount(list, h('ul', { class: 'channel-list stack gap-1' }, channels.map(ch => h('li', { class: 'row gap-1' },
      h('span', { class: 'channel-name row gap-1' }, badge(networkName(ch.network)), h('span', {}, accountName(ch)),
        h('span', { class: 'muted' }, t('social.inbox', { name: ch.inbox_name })),
        STATUS_KIND[ch.status] ? badge(t(`social.status.${ch.status}`), STATUS_KIND[ch.status]) : null),
      button({ label: t('social.unlink'), icon: 'x', variant: 'ghost', ariaLabel: `${t('social.unlink')}: ${networkName(ch.network)} ${accountName(ch)}`, onClick: () => unlink(ch) })))));
  }).catch(err => { if (mine === view.current()) mount(list, errorBox(err)); });

  // The unlinked-accounts route is the one every role may ask whether Rizamo is
  // set up. Any other failure still offers the button, whose dialog reports it.
  // frugal: costs up to two Rizamo reads per visit; a `configured` field in the API would avoid them.
  api('GET', socialPath(view, '/accounts')).then(() => true, err => err?.code !== 'rizamo_not_configured').then(configured => {
    if (mine !== view.current()) return;
    if (!configured) {
      mount(actions, view.me.role === 'superadmin'
        ? h('p', {}, `${t('social.notConfigured.admin')} `, h('a', { href: '#/integrations' }, t('social.notConfigured.link')))
        : h('p', {}, t('social.notConfigured')));
      return;
    }
    const open = () => connectDialog(view, notice, reload);
    mount(actions, h('div', {}, button({ label: t('social.connect'), icon: 'plus', variant: 'primary', onClick: open })));
    if (view.socialReturn === 'return' && !view.cache.socialReturned) {
      view.cache.socialReturned = true;
      toast(t('social.returned'));
      open();
    }
  });

  return { node };
}
