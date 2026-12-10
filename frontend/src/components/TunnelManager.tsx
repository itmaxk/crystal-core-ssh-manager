import React, { useMemo, useState } from 'react';
import {
  AlertTriangle, ArrowLeftRight, ArrowRight, Eye, EyeOff, Globe, KeyRound, Loader2, Monitor, Pencil, Play, Plus, Radar, Server, Square, Trash2, UserPlus, X, Zap,
} from 'lucide-react';
import { Host, TunnelDirection, TunnelDraft, TunnelSummary } from '../types/ssh';
import { errorMessage, useSSHStore } from '../store/useSSHStore';
import { ReassignTunnelLocalPort, SuggestTunnelLocalPort } from '../../wailsjs/go/app/App';
import { DiscoveredTunnel, ServiceDiscovery } from './ServiceDiscovery';
import { useEscape } from '../hooks/useEscape';
import { SecretCopyButton } from './SecretCopy';

interface TunnelManagerProps {
  hosts: Host[];
  tunnelsByHost: Record<string, TunnelSummary[]>;
  hostFilter: string;
  onHostFilterChange: (hostId: string) => void;
  onSave: (draft: TunnelDraft) => Promise<void>;
  onDelete: (tunnelId: string) => void;
  onStart: (tunnelId: string, hostId: string) => void;
  onStop: (tunnelId: string) => void;
  onOpenRDP: (tunnelId: string) => Promise<void>;
  onCreateMany: (hostId: string, tunnels: DiscoveredTunnel[], start: boolean) => Promise<{ created: number; errors: string[] }>;
  /** Открыть перенос ключа другому пользователю (вход под текущим закрыт). */
  onTransferKey: (hostId: string) => void;
}

const DIRECTIONS: { value: TunnelDirection; label: string; flag: string; hint: string }[] = [
  { value: 'L', label: 'Локальный', flag: '-L', hint: 'Порт на этом компьютере → адрес, доступный с сервера' },
  { value: 'R', label: 'Удалённый', flag: '-R', hint: 'Порт на сервере → адрес на этом компьютере' },
  { value: 'D', label: 'SOCKS5', flag: '-D', hint: 'Динамический прокси: весь трафик через сервер' },
];

const STATE_META: Record<TunnelSummary['state'], { label: string; dot: string; text: string }> = {
  active: { label: 'Активен', dot: 'bg-emerald-500', text: 'text-emerald-700 dark:text-emerald-300' },
  connecting: { label: 'Подключение…', dot: 'animate-pulse bg-amber-400', text: 'text-amber-700 dark:text-amber-300' },
  reconnecting: { label: 'Переподключение…', dot: 'animate-pulse bg-amber-400', text: 'text-amber-700 dark:text-amber-300' },
  error: { label: 'Ошибка', dot: 'bg-red-500', text: 'text-red-700 dark:text-red-300' },
  stopped: { label: 'Остановлен', dot: 'bg-neutral-400 dark:bg-neutral-600', text: 'text-neutral-500 dark:text-neutral-400' },
};

// "8080" и ":8080" backend слушает на 127.0.0.1 — показываем так же.
export const displayAddr = (addr: string) => {
  const a = addr.trim();
  if (/^\d+$/.test(a)) return `127.0.0.1:${a}`;
  if (a.startsWith(':')) return `127.0.0.1${a}`;
  return a;
};

export const portOf = (addr: string) => displayAddr(addr).split(':').pop() ?? addr;

const ADDR_RE = /^(?:(?:\[[0-9A-Fa-f:.]+\]|[A-Za-z0-9._-]+)?:)?(\d{1,5})$/;
const validateAddr = (addr: string): string | null => {
  const m = addr.trim().match(ADDR_RE);
  if (!m || addr.trim().startsWith('-')) return 'Укажите порт или host:port';
  const port = Number(m[1]);
  if (port < 1 || port > 65535) return 'Порт должен быть от 1 до 65535';
  return null;
};

// Туннели, которые слушают локальный порт (у -R local_addr — назначение).
const listensLocally = (t: Pick<TunnelSummary, 'direction'>) => t.direction === 'L' || t.direction === 'D';

// RDP открывается через локальный туннель на порт 3389 (на сервере или за ним).
export const isRDPTunnel = (t: Pick<TunnelSummary, 'direction' | 'remote_addr'>) =>
  t.direction === 'L' && portOf(t.remote_addr) === '3389';

const isRunning = (t: TunnelSummary) => t.state !== 'stopped' && t.state !== 'error';

export const TunnelManager: React.FC<TunnelManagerProps> = ({
  hosts, tunnelsByHost, hostFilter, onHostFilterChange, onSave, onDelete, onStart, onStop, onOpenRDP, onCreateMany, onTransferKey,
}) => {
  const [editing, setEditing] = useState<TunnelDraft | null>(null);
  const [discoverHost, setDiscoverHost] = useState<string | null>(null);
  const hasKeyedHosts = hosts.some((h) => h.key_id);
  const [confirmDeleteId, setConfirmDeleteId] = useState<string | null>(null);

  const hostById = useMemo(() => new Map(hosts.map((h) => [h.id, h])), [hosts]);
  const totalCount = useMemo(() => Object.values(tunnelsByHost).flat().length, [tunnelsByHost]);

  const groups = useMemo(() => {
    return Object.entries(tunnelsByHost)
      .filter(([hostId, list]) => list.length > 0 && hostById.has(hostId) && (!hostFilter || hostId === hostFilter))
      .map(([hostId, list]) => ({ host: hostById.get(hostId)!, tunnels: list }))
      .sort((a, b) => a.host.name.localeCompare(b.host.name));
  }, [tunnelsByHost, hostById, hostFilter]);

  // Локальный порт → туннели L/D, которые его слушают (для предупреждения о дублях).
  const sharedPorts = useMemo(() => {
    const m = new Map<string, TunnelSummary[]>();
    for (const t of Object.values(tunnelsByHost).flat()) {
      if (!listensLocally(t)) continue;
      const port = portOf(t.local_addr);
      m.set(port, [...(m.get(port) ?? []), t]);
    }
    return m;
  }, [tunnelsByHost]);

  const reassignPort = async (t: TunnelSummary) => {
    const { loadTunnels, notify } = useSSHStore.getState();
    try {
      const saved = await ReassignTunnelLocalPort(t.id);
      await loadTunnels();
      notify('info', `«${t.name}»: локальный порт теперь ${portOf(saved.local_addr)}`);
    } catch (err) {
      notify('error', `Не удалось сменить порт «${t.name}»: ${errorMessage(err)}`);
    }
  };

  const hostsWithTunnels = useMemo(
    () => hosts.filter((h) => (tunnelsByHost[h.id] || []).length > 0),
    [hosts, tunnelsByHost]
  );

  const openCreate = () => {
    const defaultHost = hostFilter || hosts.find((h) => !h.is_temporary)?.id || hosts[0]?.id || '';
    setEditing({ host_id: defaultHost, name: '', direction: 'L', local_addr: '', remote_addr: '', auto_start: false });
  };

  const handleDelete = (id: string) => {
    if (confirmDeleteId !== id) {
      setConfirmDeleteId(id);
      setTimeout(() => setConfirmDeleteId((c) => (c === id ? null : c)), 3000);
      return;
    }
    setConfirmDeleteId(null);
    onDelete(id);
  };

  return (
    <div className="flex h-full flex-col overflow-hidden px-5 py-4">
      <div className="mb-4 flex items-center justify-between gap-3">
        <div className="min-w-0">
          <h1 className="text-base font-semibold text-neutral-900 dark:text-neutral-100">SSH-туннели</h1>
          <p className="truncate text-xs text-neutral-500">Фоновый проброс портов с автопереподключением</p>
        </div>
        <div className="flex shrink-0 items-center gap-2">
          {hostsWithTunnels.length > 1 && (
            <select
              aria-label="Фильтр по серверу"
              value={hostFilter}
              onChange={(e) => onHostFilterChange(e.target.value)}
              className="rounded-lg border border-black/10 bg-white/70 px-2.5 py-1.5 text-xs outline-none focus:border-blue-500 dark:border-white/10 dark:bg-neutral-800 dark:text-neutral-200"
            >
              <option value="">Все серверы</option>
              {hostsWithTunnels.map((h) => <option key={h.id} value={h.id}>{h.name}</option>)}
            </select>
          )}
          <button
            type="button"
            onClick={() => setDiscoverHost(hostFilter)}
            disabled={!hasKeyedHosts}
            title="Подключиться по SSH, найти сервисы на сервере и создать туннели к ним"
            className="flex items-center gap-1.5 whitespace-nowrap rounded-lg border border-black/10 px-3 py-1.5 text-xs font-medium text-neutral-700 hover:bg-black/5 disabled:opacity-50 dark:border-white/10 dark:text-neutral-200 dark:hover:bg-white/10"
          >
            <Radar className="h-3.5 w-3.5" /> <span className="hidden sm:inline">Найти сервисы</span>
          </button>
          <button
            type="button"
            onClick={openCreate}
            disabled={hosts.length === 0}
            className="flex items-center gap-1.5 whitespace-nowrap rounded-lg bg-blue-600 px-3 py-1.5 text-xs font-medium text-white hover:bg-blue-500 disabled:opacity-50"
          >
            <Plus className="h-3.5 w-3.5" /> Новый туннель
          </button>
        </div>
      </div>

      {hostFilter && hostById.has(hostFilter) && (
        <div className="mb-3 flex items-center gap-2 text-xs text-neutral-500">
          <span>Показаны туннели сервера «{hostById.get(hostFilter)!.name}»</span>
          <button type="button" onClick={() => onHostFilterChange('')} className="font-medium text-blue-600 hover:underline dark:text-blue-400">
            Показать все
          </button>
        </div>
      )}

      {totalCount === 0 || groups.length === 0 ? (
        <div className="flex flex-1 flex-col items-center justify-center rounded-2xl border border-dashed border-black/15 p-8 text-center dark:border-white/15">
          <ArrowLeftRight className="mb-3 h-8 w-8 text-neutral-400" />
          <p className="text-sm font-medium text-neutral-700 dark:text-neutral-300">
            {hosts.length === 0 ? 'Сначала добавьте сервер' : hostFilter ? 'У этого сервера пока нет туннелей' : 'Туннелей пока нет'}
          </p>
          <p className="mt-1 max-w-sm text-xs text-neutral-500">
            Пробросьте базу данных на localhost, откройте локальный сервис наружу через сервер или поднимите SOCKS5-прокси.
          </p>
          {hosts.length > 0 && (
            <div className="mt-4 flex flex-wrap justify-center gap-2">
              {hasKeyedHosts && (
                <button type="button" onClick={() => setDiscoverHost(hostFilter)} className="flex items-center gap-1.5 rounded-lg bg-blue-600 px-3.5 py-2 text-xs font-medium text-white hover:bg-blue-500">
                  <Radar className="h-3.5 w-3.5" /> Найти сервисы на сервере
                </button>
              )}
              <button type="button" onClick={openCreate} className="flex items-center gap-1.5 rounded-lg border border-black/10 px-3.5 py-2 text-xs font-medium hover:bg-black/5 dark:border-white/10 dark:hover:bg-white/10">
                <Plus className="h-3.5 w-3.5" /> Создать вручную
              </button>
            </div>
          )}
        </div>
      ) : (
        <div className="flex-1 space-y-4 overflow-y-auto pb-4 pr-1">
          {groups.map(({ host, tunnels }) => (
            <section key={host.id} aria-label={`Туннели ${host.name}`}>
              <div className="mb-1.5 flex items-center gap-2 px-0.5">
                <span className="h-2 w-2 shrink-0 rounded-full" style={{ backgroundColor: host.tab_color }} />
                <span className="truncate text-xs font-semibold text-neutral-700 dark:text-neutral-200">{host.name}</span>
                <span className="truncate font-mono text-[11px] text-neutral-500">{host.username}@{host.hostname}:{host.port}</span>
                {!host.key_id && (
                  <span className="inline-flex items-center gap-1 rounded bg-amber-500/15 px-1.5 py-0.5 text-[10px] font-medium text-amber-700 dark:text-amber-300">
                    <AlertTriangle className="h-2.5 w-2.5" /> Нет ключа
                  </span>
                )}
                {host.key_id && (
                  <button
                    type="button"
                    onClick={() => setDiscoverHost(host.id)}
                    title="Найти на этом сервере сервисы без туннелей"
                    className="ml-auto flex shrink-0 items-center gap-1 rounded px-1.5 py-0.5 text-[11px] font-medium text-blue-600 hover:bg-blue-500/10 dark:text-blue-400"
                  >
                    <Radar className="h-3 w-3" /> Найти сервисы
                  </button>
                )}
              </div>
              <div className="space-y-2">
                {tunnels.map((t) => (
                  <TunnelRow
                    key={t.id}
                    tunnel={t}
                    sharedPortWith={listensLocally(t) ? (sharedPorts.get(portOf(t.local_addr)) ?? []).filter((o) => o.id !== t.id).map((o) => o.name) : []}
                    onReassignPort={() => reassignPort(t)}
                    loginUser={host.username}
                    onTransferKey={host.key_id && !host.jump_host_id ? () => onTransferKey(host.id) : undefined}
                    confirmDelete={confirmDeleteId === t.id}
                    onToggle={() => (isRunning(t) ? onStop(t.id) : onStart(t.id, t.host_id))}
                    onEdit={() => setEditing({
                      id: t.id, host_id: t.host_id, name: t.name, direction: t.direction,
                      local_addr: t.local_addr, remote_addr: t.remote_addr, auto_start: t.auto_start,
                      rdp_username: t.rdp_username, rdp_domain: t.rdp_domain, has_rdp_password: t.has_rdp_password,
                    })}
                    onDelete={() => handleDelete(t.id)}
                    onOpenRDP={isRDPTunnel(t) ? () => onOpenRDP(t.id) : undefined}
                  />
                ))}
              </div>
            </section>
          ))}
        </div>
      )}

      {discoverHost !== null && (
        <ServiceDiscovery
          hosts={hosts}
          initialHostId={discoverHost}
          onClose={() => setDiscoverHost(null)}
          onCreate={onCreateMany}
        />
      )}

      {editing && (
        <TunnelForm
          initial={editing}
          hosts={hosts}
          isRunning={Boolean(editing.id && Object.values(tunnelsByHost).flat().some((t) => t.id === editing.id && isRunning(t)))}
          onCancel={() => setEditing(null)}
          onSubmit={async (draft) => {
            await onSave(draft);
            setEditing(null);
          }}
        />
      )}
    </div>
  );
};

const TunnelRow: React.FC<{
  tunnel: TunnelSummary;
  /** Другие туннели с тем же локальным портом: вместе они не запустятся. */
  sharedPortWith: string[];
  onReassignPort: () => Promise<void>;
  /** Пользователь, под которым туннель входит на сервер. */
  loginUser: string;
  onTransferKey?: () => void;
  confirmDelete: boolean;
  onToggle: () => void;
  onEdit: () => void;
  onDelete: () => void;
  onOpenRDP?: () => Promise<void>;
}> = ({ tunnel: t, sharedPortWith, onReassignPort, loginUser, onTransferKey, confirmDelete, onToggle, onEdit, onDelete, onOpenRDP }) => {
  const meta = STATE_META[t.state];
  const [reassigning, setReassigning] = useState(false);
  const [rdpPending, setRdpPending] = useState(false);
  const openRDP = async () => {
    if (!onOpenRDP || rdpPending) return;
    setRdpPending(true);
    try { await onOpenRDP(); } finally { setRdpPending(false); }
  };
  const running = isRunning(t);
  const dir = DIRECTIONS.find((d) => d.value === t.direction);

  return (
    <div className={`rounded-xl border bg-white/65 p-3 backdrop-blur-md dark:bg-neutral-900/60 ${
      t.state === 'active' ? 'border-emerald-500/30' : t.state === 'error' ? 'border-red-500/30' : 'border-black/10 dark:border-white/10'
    }`}>
      <div className="flex items-center justify-between gap-3">
        <div className="min-w-0 flex-1">
          <div className="flex items-center gap-2">
            <span className={`h-2 w-2 shrink-0 rounded-full ${meta.dot}`} title={meta.label} role="img" aria-label={meta.label} />
            <span
              title={dir ? `${dir.label} (${dir.flag})` : undefined}
              className="shrink-0 whitespace-nowrap rounded bg-blue-500/15 px-1.5 py-0.5 font-mono text-[10px] font-semibold text-blue-700 dark:text-blue-300"
            >
              {dir?.flag ?? t.direction}
            </span>
            <span className="truncate text-sm font-semibold text-neutral-900 dark:text-neutral-100">{t.name}</span>
            {isRDPTunnel(t) && t.rdp_username && (
              <span
                title={t.has_rdp_password ? `Вход как ${t.rdp_username} — пароль сохранён` : `Логин ${t.rdp_username}, пароль спросит RDP-клиент`}
                className="inline-flex min-w-0 shrink items-center gap-0.5 rounded bg-black/5 px-1.5 py-0.5 text-[10px] text-neutral-600 dark:bg-white/10 dark:text-neutral-300"
              >
                <KeyRound className={`h-2.5 w-2.5 shrink-0 ${t.has_rdp_password ? 'text-amber-500' : ''}`} />
                <span className="truncate">{t.rdp_username}</span>
              </span>
            )}
            {t.auto_start && (
              <span title="Запускается вместе с приложением" className="inline-flex shrink-0 items-center gap-0.5 rounded bg-black/5 px-1.5 py-0.5 text-[10px] text-neutral-600 dark:bg-white/10 dark:text-neutral-300">
                <Zap className="h-2.5 w-2.5" /> Авто
              </span>
            )}
          </div>
          <TunnelMapping tunnel={t} />
        </div>

        <div className="flex shrink-0 items-center gap-1">
          <span className={`mr-1 hidden whitespace-nowrap text-[11px] font-medium md:inline ${meta.text}`}>
            {meta.label}
            {t.state === 'active' && t.active_conns > 0 && ` · ${t.active_conns} соед.`}
          </span>
          {isRDPTunnel(t) && t.has_rdp_password && (
            <SecretCopyButton source={{ kind: 'rdp', id: t.id }} label="Пароль" title={`Скопировать пароль RDP для ${t.rdp_username}`} />
          )}
          {onOpenRDP && (
            <button
              type="button"
              onClick={openRDP}
              disabled={rdpPending}
              title={running ? 'Открыть удалённый рабочий стол' : 'Запустить туннель и открыть удалённый рабочий стол'}
              className="flex items-center gap-1 whitespace-nowrap rounded-lg bg-black/5 px-2.5 py-1.5 text-xs font-medium text-neutral-700 hover:bg-black/10 disabled:opacity-60 dark:bg-white/10 dark:text-neutral-200 dark:hover:bg-white/15"
            >
              {rdpPending ? <Loader2 className="h-3 w-3 animate-spin" /> : <Monitor className="h-3 w-3" />}
              RDP
            </button>
          )}
          <button
            type="button"
            onClick={onToggle}
            aria-label={running ? 'Остановить туннель' : 'Запустить туннель'}
            className={`flex items-center gap-1 rounded-lg px-2.5 py-1.5 text-xs font-medium transition ${
              running
                ? 'bg-black/5 text-neutral-700 hover:bg-black/10 dark:bg-white/10 dark:text-neutral-200 dark:hover:bg-white/15'
                : 'bg-blue-600 text-white hover:bg-blue-500'
            }`}
          >
            {running ? <Square className="h-3 w-3 fill-current" /> : <Play className="h-3 w-3 fill-current" />}
            {running ? 'Стоп' : 'Старт'}
          </button>
          <button type="button" onClick={onEdit} aria-label="Изменить туннель" title="Изменить" className="rounded-lg p-1.5 text-neutral-500 hover:bg-black/5 dark:hover:bg-white/10">
            <Pencil className="h-3.5 w-3.5" />
          </button>
          <button
            type="button"
            onClick={onDelete}
            aria-label="Удалить туннель"
            className={`flex items-center gap-1 rounded-lg px-1.5 py-1.5 text-xs font-medium ${
              confirmDelete ? 'bg-red-600 text-white' : 'text-neutral-400 hover:bg-red-500/10 hover:text-red-600'
            }`}
          >
            <Trash2 className="h-3.5 w-3.5" /> {confirmDelete && <span>Удалить?</span>}
          </button>
        </div>
      </div>

      {sharedPortWith.length > 0 && (
        <div className="mt-2 flex items-center justify-between gap-3 rounded-md bg-amber-500/10 px-2 py-1.5 text-[11px] text-amber-800 dark:text-amber-200">
          <span className="flex min-w-0 items-center gap-1.5">
            <AlertTriangle className="h-3 w-3 shrink-0" />
            <span>Порт {portOf(t.local_addr)} также у {sharedPortWith.map((n) => `«${n}»`).join(', ')} — одновременно они не запустятся.</span>
          </span>
          <button
            type="button"
            disabled={reassigning}
            onClick={async () => { setReassigning(true); try { await onReassignPort(); } finally { setReassigning(false); } }}
            className="flex shrink-0 items-center gap-1 rounded-md bg-amber-600 px-2 py-1 font-medium text-white hover:bg-amber-500 disabled:opacity-60"
          >
            {reassigning && <Loader2 className="h-3 w-3 animate-spin" />}
            Сменить на свободный
          </button>
        </div>
      )}

      {t.state === 'error' || (t.state === 'reconnecting' && t.last_error) ? (
        <p title={t.last_error} className={`mt-2 line-clamp-2 break-all rounded-md px-2 py-1 font-mono text-[11px] ${
          t.state === 'error' ? 'bg-red-500/10 text-red-700 dark:text-red-300' : 'bg-amber-500/10 text-amber-700 dark:text-amber-300'
        }`}>
          {t.last_error || 'Неизвестная ошибка'}
        </p>
      ) : null}

      {t.state === 'error' && onTransferKey && t.last_error?.includes('сервер отклонил ключ') && (
        <div className="mt-1.5 flex items-center justify-between gap-3 text-[11px] text-neutral-600 dark:text-neutral-400">
          <span className="min-w-0">
            Туннель входит как <span className="font-mono text-neutral-800 dark:text-neutral-200">{loginUser}</span>.
            {loginUser === 'root' ? ' Если вход под root закрыт, перенесите ключ новому пользователю.' : ' Если на сервере работает другой пользователь, перенесите ключ ему.'}
          </span>
          <button
            type="button"
            onClick={onTransferKey}
            className="flex shrink-0 items-center gap-1 rounded-md bg-blue-600 px-2 py-1 font-medium text-white hover:bg-blue-500"
          >
            <UserPlus className="h-3 w-3" /> Перенести ключ
          </button>
        </div>
      )}
    </div>
  );
};

const TunnelMapping: React.FC<{ tunnel: Pick<TunnelSummary, 'direction' | 'local_addr' | 'remote_addr'> }> = ({ tunnel: t }) => {
  const chip = (icon: React.ReactNode, text: string, where: string) => (
    <span title={where} className="inline-flex min-w-0 items-center gap-1">
      {icon}<span className="break-all">{text}</span>
    </span>
  );
  const local = <Globe className="h-3 w-3 shrink-0 text-neutral-400" aria-label="этот компьютер" />;
  const server = <Server className="h-3 w-3 shrink-0 text-neutral-400" aria-label="сервер" />;
  const arrow = <ArrowRight className="h-3 w-3 shrink-0 text-neutral-400" aria-hidden />;

  return (
    <div className="mt-1 flex min-w-0 flex-wrap items-center gap-x-1.5 gap-y-0.5 font-mono text-xs text-neutral-600 dark:text-neutral-400">
      {t.direction === 'L' && <>{chip(local, displayAddr(t.local_addr), 'Слушает на этом компьютере')}{arrow}{chip(server, t.remote_addr, 'Адрес со стороны сервера')}</>}
      {t.direction === 'R' && <>{chip(server, displayAddr(t.remote_addr), 'Слушает на сервере')}{arrow}{chip(local, t.local_addr, 'Адрес на этом компьютере')}</>}
      {t.direction === 'D' && <>{chip(local, `socks5://${displayAddr(t.local_addr)}`, 'SOCKS5-прокси на этом компьютере')}</>}
    </div>
  );
};

const PLATFORM = typeof navigator === 'undefined' ? 'linux'
  : /Windows/i.test(navigator.userAgent) ? 'windows'
  : /Mac/i.test(navigator.userAgent) ? 'mac' : 'linux';

const RDP_AUTOLOGIN_HINT: Record<typeof PLATFORM, string> = {
  windows: 'mstsc получит логин и пароль через диспетчер учётных данных Windows только на время подключения.',
  linux: 'Пароль передаётся в FreeRDP (пакет freerdp3-x11 или freerdp2-x11); Remmina получит только логин.',
  mac: 'Windows App не принимает пароль извне: подставится только логин, пароль можно запомнить в самом Windows App.',
};

const RDPLoginFields: React.FC<{
  draft: TunnelDraft;
  setDraft: React.Dispatch<React.SetStateAction<TunnelDraft>>;
}> = ({ draft, setDraft }) => {
  const [show, setShow] = useState(false);
  const hasSaved = Boolean(draft.has_rdp_password) && !draft.rdp_forget_password;
  const set = (patch: Partial<TunnelDraft>) => setDraft((d) => ({ ...d, ...patch }));
  const field = inputClass(false).replace('font-mono ', '');

  return (
    <fieldset className="space-y-2 rounded-lg border border-black/10 p-3 dark:border-white/10">
      <legend className="flex items-center gap-1.5 px-1 text-xs font-medium text-neutral-700 dark:text-neutral-300">
        <KeyRound className="h-3 w-3 text-amber-500" /> Вход в удалённый рабочий стол
        <span className="font-normal text-neutral-400">— необязательно</span>
      </legend>
      <div className="grid grid-cols-[minmax(0,3fr)_minmax(0,2fr)] gap-2">
        <div>
          <label htmlFor="rdp-user" className="mb-1 block text-[11px] text-neutral-600 dark:text-neutral-400">Логин</label>
          <input id="rdp-user" type="text" autoComplete="off" spellCheck={false} value={draft.rdp_username ?? ''}
            onChange={(e) => set({ rdp_username: e.target.value })} placeholder="Administrator" className={field} />
        </div>
        <div>
          <label htmlFor="rdp-domain" className="mb-1 block text-[11px] text-neutral-600 dark:text-neutral-400">Домен</label>
          <input id="rdp-domain" type="text" autoComplete="off" spellCheck={false} value={draft.rdp_domain ?? ''}
            onChange={(e) => set({ rdp_domain: e.target.value })} placeholder="необязательно" className={field} />
        </div>
      </div>
      <div>
        <div className="mb-1 flex items-center justify-between">
          <label htmlFor="rdp-password" className="text-[11px] text-neutral-600 dark:text-neutral-400">Пароль</label>
          {hasSaved && (
            <button type="button" onClick={() => set({ rdp_forget_password: true, rdp_password: '' })} className="text-[11px] font-medium text-red-600 hover:underline dark:text-red-400">
              Удалить сохранённый
            </button>
          )}
          {draft.has_rdp_password && draft.rdp_forget_password && (
            <button type="button" onClick={() => set({ rdp_forget_password: false })} className="text-[11px] font-medium text-blue-600 hover:underline dark:text-blue-400">
              Вернуть сохранённый
            </button>
          )}
        </div>
        <div className="relative">
          <input
            id="rdp-password"
            type={show ? 'text' : 'password'}
            autoComplete="new-password"
            value={draft.rdp_password ?? ''}
            disabled={!(draft.rdp_username ?? '').trim()}
            onChange={(e) => set({ rdp_password: e.target.value, rdp_forget_password: false })}
            placeholder={hasSaved ? 'Сохранён — оставьте пустым, чтобы не менять' : draft.rdp_forget_password ? 'Будет удалён при сохранении' : ''}
            className={`${field} pr-9 disabled:opacity-50`}
          />
          <button type="button" onClick={() => setShow((v) => !v)} aria-label={show ? 'Скрыть пароль' : 'Показать пароль'} className="absolute right-1.5 top-1/2 -translate-y-1/2 rounded p-1 text-neutral-400 hover:text-neutral-700 dark:hover:text-neutral-200">
            {show ? <EyeOff className="h-3.5 w-3.5" /> : <Eye className="h-3.5 w-3.5" />}
          </button>
        </div>
      </div>
      <p className="text-[11px] text-neutral-500">
        Пароль хранится зашифрованным (AES-256-GCM, мастер-ключ в системном хранилище). {RDP_AUTOLOGIN_HINT[PLATFORM]}
      </p>
    </fieldset>
  );
};

export const inputClass = (invalid: boolean) =>
  `w-full rounded-lg border bg-black/[0.03] px-3 py-1.5 font-mono text-sm outline-none focus:border-blue-500 dark:bg-white/5 dark:text-white ${
    invalid ? 'border-red-500/60' : 'border-black/10 dark:border-white/10'
  }`;

const TunnelForm: React.FC<{
  initial: TunnelDraft;
  hosts: Host[];
  isRunning: boolean;
  onCancel: () => void;
  onSubmit: (draft: TunnelDraft) => Promise<void>;
}> = ({ initial, hosts, isRunning: running, onCancel, onSubmit }) => {
  const [draft, setDraft] = useState<TunnelDraft>(initial);
  const [touched, setTouched] = useState(false);
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const isEdit = Boolean(initial.id);
  const host = hosts.find((h) => h.id === draft.host_id);

  useEscape(onCancel);

  const set = <K extends keyof TunnelDraft>(key: K, value: TunnelDraft[K]) => setDraft((d) => ({ ...d, [key]: value }));

  const localErr = validateAddr(draft.local_addr);
  const remoteErr = draft.direction === 'D' ? null : validateAddr(draft.remote_addr);
  const nameErr = draft.name.trim() ? null : 'Введите название';
  const hostErr = draft.host_id ? null : 'Выберите сервер';
  const invalid = Boolean(localErr || remoteErr || nameErr || hostErr);

  // Поля в порядке движения трафика: откуда слушаем → куда пробрасываем.
  const fields = {
    L: [
      { key: 'local_addr' as const, label: 'Локальный порт', placeholder: '15432', err: localErr },
      { key: 'remote_addr' as const, label: 'Адрес со стороны сервера', placeholder: 'localhost:5432', err: remoteErr },
    ],
    R: [
      { key: 'remote_addr' as const, label: 'Порт на сервере', placeholder: '8080', err: remoteErr },
      { key: 'local_addr' as const, label: 'Адрес на этом компьютере', placeholder: 'localhost:3000', err: localErr },
    ],
    D: [
      { key: 'local_addr' as const, label: 'Локальный порт SOCKS5', placeholder: '1080', err: localErr },
    ],
  }[draft.direction];

  const sshPreview = useMemo(() => {
    if (!host) return '';
    const target = `${host.username}@${host.hostname}${host.port !== 22 ? ` -p ${host.port}` : ''}`;
    const l = displayAddr(draft.local_addr || '…');
    const r = draft.remote_addr || '…';
    if (draft.direction === 'L') return `ssh -N -L ${l}:${r} ${target}`;
    if (draft.direction === 'R') return `ssh -N -R ${displayAddr(r)}:${draft.local_addr || '…'} ${target}`;
    return `ssh -N -D ${l} ${target}`;
  }, [draft, host]);

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    setTouched(true);
    if (invalid) return;
    setSubmitting(true);
    setError(null);
    try {
      await onSubmit({
        ...draft,
        name: draft.name.trim(),
        local_addr: draft.local_addr.trim(),
        remote_addr: draft.direction === 'D' ? '' : draft.remote_addr.trim(),
        // undefined — учётные данные RDP не трогаем (туннель не RDP).
        rdp_username: isRDPTunnel(draft) ? (draft.rdp_username ?? '').trim() : undefined,
        rdp_domain: (draft.rdp_domain ?? '').trim(),
      });
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/40 p-4 backdrop-blur-sm">
      <div role="dialog" aria-modal="true" aria-labelledby="tunnel-form-title" className="max-h-full w-full max-w-[500px] overflow-y-auto rounded-2xl border border-black/10 bg-white/95 shadow-2xl dark:border-white/10 dark:bg-neutral-900/95">
        <div className="flex items-center justify-between border-b border-black/10 px-5 py-3.5 dark:border-white/10">
          <h2 id="tunnel-form-title" className="text-sm font-semibold">{isEdit ? 'Изменить туннель' : 'Новый туннель'}</h2>
          <button type="button" onClick={onCancel} aria-label="Закрыть" className="rounded-lg p-1.5 text-neutral-400 hover:bg-black/5 dark:hover:bg-white/10">
            <X className="h-4 w-4" />
          </button>
        </div>

        <form onSubmit={handleSubmit} noValidate className="space-y-3.5 p-5">
          <div className="grid grid-cols-2 gap-2.5">
            <div>
              <label htmlFor="tunnel-host" className="mb-1 block text-xs font-medium text-neutral-600 dark:text-neutral-400">Сервер</label>
              <select
                id="tunnel-host"
                value={draft.host_id}
                disabled={isEdit}
                onChange={(e) => set('host_id', e.target.value)}
                className="w-full rounded-lg border border-black/10 bg-black/[0.03] px-2.5 py-1.5 text-sm outline-none focus:border-blue-500 disabled:opacity-60 dark:border-white/10 dark:bg-neutral-800 dark:text-white"
              >
                {!draft.host_id && <option value="">—</option>}
                {hosts.map((h) => <option key={h.id} value={h.id}>{h.name}{h.is_temporary ? ' (временный)' : ''}</option>)}
              </select>
            </div>
            <div>
              <label htmlFor="tunnel-name" className="mb-1 block text-xs font-medium text-neutral-600 dark:text-neutral-400">Название</label>
              <input
                id="tunnel-name"
                type="text"
                autoFocus
                value={draft.name}
                onChange={(e) => set('name', e.target.value)}
                placeholder="Postgres prod"
                className={inputClass(touched && Boolean(nameErr)).replace('font-mono ', '')}
              />
            </div>
          </div>

          {host && !host.key_id && (
            <div className="flex items-start gap-2 rounded-lg border border-amber-500/30 bg-amber-500/10 px-3 py-2 text-xs text-amber-800 dark:text-amber-200">
              <AlertTriangle className="mt-0.5 h-3.5 w-3.5 shrink-0" />
              У сервера не назначен SSH-ключ — туннель не запустится. Назначьте ключ через One-Click Bootstrap.
            </div>
          )}

          <div>
            <span className="mb-1 block text-xs font-medium text-neutral-600 dark:text-neutral-400">Тип</span>
            <div role="radiogroup" aria-label="Тип туннеля" className="grid grid-cols-3 gap-1 rounded-lg bg-black/5 p-1 dark:bg-white/5">
              {DIRECTIONS.map((d) => (
                <button
                  key={d.value}
                  type="button"
                  role="radio"
                  aria-checked={draft.direction === d.value}
                  onClick={() => set('direction', d.value)}
                  className={`rounded-md px-2 py-1.5 text-xs font-medium transition ${
                    draft.direction === d.value
                      ? 'bg-white text-neutral-900 shadow-sm dark:bg-neutral-700 dark:text-white'
                      : 'text-neutral-600 hover:text-neutral-900 dark:text-neutral-400 dark:hover:text-white'
                  }`}
                >
                  {d.label} <span className="font-mono text-[10px] opacity-60">{d.flag}</span>
                </button>
              ))}
            </div>
            <p className="mt-1 text-[11px] text-neutral-500">{DIRECTIONS.find((d) => d.value === draft.direction)?.hint}</p>
          </div>

          {draft.direction === 'L' && !isRDPTunnel(draft) && (
            <button
              type="button"
              onClick={async () => {
                // Свободный порт: 13389, 13390, … — чтобы RDP к разным серверам не делили порт.
                let local = draft.local_addr.trim();
                if (!local) {
                  local = String(await SuggestTunnelLocalPort('localhost:3389', draft.id ?? '').catch(() => 13389));
                }
                setDraft((d) => ({ ...d, name: d.name.trim() ? d.name : 'RDP', local_addr: local, remote_addr: 'localhost:3389' }));
              }}
              className="-mt-1.5 inline-flex items-center gap-1.5 rounded-md border border-black/10 px-2 py-1 text-[11px] font-medium text-neutral-700 hover:bg-black/5 dark:border-white/10 dark:text-neutral-300 dark:hover:bg-white/10"
            >
              <Monitor className="h-3 w-3" /> Шаблон: удалённый рабочий стол (RDP, порт 3389)
            </button>
          )}

          <div className={`grid items-start gap-2 ${fields.length === 2 ? 'grid-cols-[1fr_auto_1fr]' : 'grid-cols-1'}`}>
            {fields.map((f, i) => (
              <React.Fragment key={f.key}>
                {i === 1 && <ArrowRight className="mt-7 h-4 w-4 text-neutral-400" aria-hidden />}
                <div className="min-w-0">
                  <label htmlFor={`tunnel-${f.key}`} className="mb-1 block text-xs font-medium text-neutral-600 dark:text-neutral-400">{f.label}</label>
                  <input
                    id={`tunnel-${f.key}`}
                    type="text"
                    inputMode="url"
                    value={draft[f.key]}
                    onChange={(e) => set(f.key, e.target.value)}
                    placeholder={f.placeholder}
                    aria-invalid={touched && Boolean(f.err)}
                    className={inputClass(touched && Boolean(f.err))}
                  />
                  {touched && f.err && <p className="mt-1 text-[11px] text-red-600 dark:text-red-400">{f.err}</p>}
                  {f.key === 'local_addr' && draft.direction !== 'R' && (
                    <button
                      type="button"
                      onClick={async () => {
                        try {
                          const port = await SuggestTunnelLocalPort(draft.remote_addr, draft.id ?? '');
                          set('local_addr', String(port));
                        } catch (err) {
                          setError(errorMessage(err));
                        }
                      }}
                      className="mt-1 text-[11px] font-medium text-blue-600 hover:underline dark:text-blue-400"
                    >
                      Подобрать свободный порт
                    </button>
                  )}
                </div>
              </React.Fragment>
            ))}
          </div>
          <p className="-mt-1.5 text-[11px] text-neutral-500">
            {draft.direction === 'R' ? (
              <>Только порт — сервер слушает на 127.0.0.1. Для <span className="font-mono">0.0.0.0:порт</span> на сервере нужен <span className="font-mono">GatewayPorts yes</span>.</>
            ) : (
              <>Только порт — слушать на 127.0.0.1. Укажите <span className="font-mono">0.0.0.0:порт</span>, чтобы открыть доступ из сети.</>
            )}
          </p>

          {isRDPTunnel(draft) && (
            <p className="-mt-1.5 rounded-lg bg-blue-500/10 px-3 py-2 text-[11px] text-blue-800 dark:text-blue-200">
              Кнопка «RDP» в списке поднимет туннель и откроет удалённый рабочий стол. Если Windows-машина находится за сервером, укажите её адрес вместо <span className="font-mono">localhost</span>, например <span className="font-mono">10.0.0.5:3389</span>.
            </p>
          )}

          {isRDPTunnel(draft) && <RDPLoginFields draft={draft} setDraft={setDraft} />}

          {sshPreview && (
            <div className="rounded-lg border border-black/10 bg-black/[0.03] px-3 py-2 dark:border-white/10 dark:bg-white/5">
              <div className="mb-0.5 text-[10px] font-medium uppercase tracking-wider text-neutral-500">Эквивалент в OpenSSH</div>
              <code className="block break-all font-mono text-xs text-neutral-700 dark:text-neutral-300">{sshPreview}</code>
            </div>
          )}

          <label className="flex cursor-pointer items-center gap-2 text-xs">
            <input type="checkbox" checked={draft.auto_start} onChange={(e) => set('auto_start', e.target.checked)} />
            Запускать вместе с приложением
          </label>

          {running && (
            <p className="text-[11px] text-neutral-500">Туннель сейчас работает — после сохранения он будет перезапущен.</p>
          )}
          {error && <div role="alert" className="rounded-lg border border-red-500/30 bg-red-500/10 px-3 py-2 text-xs text-red-700 dark:text-red-300">{error}</div>}

          <div className="flex justify-end gap-2 pt-1">
            <button type="button" onClick={onCancel} className="rounded-lg px-3.5 py-1.5 text-xs font-medium hover:bg-black/5 dark:hover:bg-white/10">Отмена</button>
            <button type="submit" disabled={submitting || (touched && invalid)} className="flex items-center gap-1.5 rounded-lg bg-blue-600 px-4 py-1.5 text-xs font-medium text-white hover:bg-blue-500 disabled:opacity-50">
              {submitting && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
              {isEdit ? 'Сохранить' : 'Создать'}
            </button>
          </div>
        </form>
      </div>
    </div>
  );
};
