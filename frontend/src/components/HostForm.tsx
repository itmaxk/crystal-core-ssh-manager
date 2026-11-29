import React, { useMemo, useRef, useState } from 'react';
import { AlertTriangle, Loader2, Lock, Sparkles, X } from 'lucide-react';
import { EnvTag, Host, HostDraft, HostGroup, SSHKey } from '../types/ssh';
import { GROUP_COLORS, groupColor, errorMessage } from '../store/useSSHStore';
import { countryName } from '../utils/countries';
import { CountryFlag } from './CountryFlag';
import { CountryPicker } from './CountryPicker';
import { inputClass } from './TunnelManager';
import { useEscape } from '../hooks/useEscape';

const HOSTNAME_RE = /^[A-Za-z0-9._:%\[\]-]+$/;
// Те же правила, что в internal/ssh/validate.go.
const USERNAME_BAD_RE = /[\s:"'\u0000-\u001f\u007f]/;

const labelClass = 'mb-1 block text-xs font-medium text-neutral-600 dark:text-neutral-400';
const selectClass =
  'w-full rounded-lg border border-black/10 bg-black/[0.03] px-2.5 py-1.5 text-sm outline-none focus:border-blue-500 dark:border-white/10 dark:bg-neutral-800 dark:text-white';

export const newHostDraft = (keys: SSHKey[], groups: HostGroup[]): HostDraft => {
  const group = groups.find((g) => g.name === 'dev') ?? groups[0];
  return {
    name: '',
    hostname: '',
    port: 22,
    username: 'root',
    key_id: keys.find((k) => k.is_default)?.id ?? '',
    jump_host_id: '',
    env_tag: group?.name ?? 'dev',
    tab_color: group?.color ?? '#107C10',
    is_temporary: false,
    country_code: '',
    country_locked: false,
  };
};

export const hostToDraft = (h: Host): HostDraft => ({
  id: h.id,
  name: h.name,
  hostname: h.hostname,
  port: h.port,
  username: h.username,
  key_id: h.key_id ?? '',
  jump_host_id: h.jump_host_id ?? '',
  env_tag: h.env_tag,
  tab_color: h.tab_color,
  is_temporary: h.is_temporary,
  country_code: h.country_code ?? '',
  country_locked: Boolean(h.country_locked),
});

interface HostFormProps {
  initial: HostDraft;
  hosts: Host[];
  keys: SSHKey[];
  groups: HostGroup[];
  /** Число работающих туннелей хоста: их переподключат при смене адреса или ключа. */
  runningTunnels: number;
  onCancel: () => void;
  onSubmit: (draft: HostDraft, updateCountry: boolean) => Promise<void>;
  onCreateGroup: (name: string, color: string) => Promise<HostGroup>;
  onDetectCountry: (hostname: string) => Promise<string>;
}

export const HostForm: React.FC<HostFormProps> = ({
  initial, hosts, keys, groups, runningTunnels, onCancel, onSubmit, onCreateGroup, onDetectCountry,
}) => {
  const [draft, setDraft] = useState<HostDraft>(initial);
  const [portText, setPortText] = useState(String(initial.port));
  const [touched, setTouched] = useState(false);
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [countryPickerOpen, setCountryPickerOpen] = useState(false);
  const [detecting, setDetecting] = useState(false);
  const countryRequest = useRef(0);
  const [countryChoice, setCountryChoice] = useState<Pick<HostDraft, 'country_code' | 'country_locked'> | null>(null);
  const [newGroupOpen, setNewGroupOpen] = useState(false);
  const [newGroupName, setNewGroupName] = useState('');
  const [newGroupColor, setNewGroupColor] = useState(GROUP_COLORS[4]);
  const [groupBusy, setGroupBusy] = useState(false);
  const isEdit = Boolean(initial.id);

  useEscape(onCancel, !countryPickerOpen && !newGroupOpen);

  const set = <K extends keyof HostDraft>(key: K, value: HostDraft[K]) => setDraft((d) => ({ ...d, [key]: value }));

  const setGroup = (env: EnvTag, color?: string) =>
    setDraft((d) => {
      const currentColor = groupColor(d.env_tag, groups);
      return {
        ...d,
        env_tag: env,
        // Цвет вкладки следует за группой, если его не меняли вручную.
        tab_color: d.tab_color === currentColor ? (color ?? groupColor(env, groups)) : d.tab_color,
      };
    });

  const hostname = draft.hostname.trim();
  const savedHost = hosts.find((h) => h.id === draft.id) ?? initial;
  const country = countryChoice ?? {
    country_code: savedHost.country_locked || savedHost.hostname === hostname ? savedHost.country_code : '',
    country_locked: savedHost.country_locked,
  };
  const username = draft.username.trim();
  const port = Number(portText);

  const hostnameErr = !hostname ? 'Введите адрес'
    : hostname.startsWith('-') || !HOSTNAME_RE.test(hostname) ? 'Недопустимые символы' : null;
  const usernameErr = !username ? 'Введите пользователя'
    : username.startsWith('-') || USERNAME_BAD_RE.test(username) ? 'Недопустимые символы' : null;
  const portErr = Number.isInteger(port) && port >= 1 && port <= 65535 ? null : '1–65535';
  const invalid = Boolean(hostnameErr || usernameErr || portErr);

  // Нельзя выбрать себя и сервер, который сам ходит через этот хост (цикл).
  const jumpCandidates = useMemo(
    () => hosts.filter((h) => h.id !== draft.id && (!draft.id || h.jump_host_id !== draft.id)),
    [hosts, draft.id]
  );
  const jumpHost = hosts.find((h) => h.id === draft.jump_host_id);
  const selectedKey = keys.find((k) => k.id === draft.key_id);

  const connectionChanged =
    isEdit &&
    (hostname !== initial.hostname || port !== initial.port || username !== initial.username || draft.key_id !== initial.key_id);

  const sshPreview = useMemo(() => {
    const parts = ['ssh'];
    if (port && port !== 22) parts.push(`-p ${port}`);
    if (jumpHost) parts.push(`-J ${jumpHost.username}@${jumpHost.hostname}${jumpHost.port !== 22 ? `:${jumpHost.port}` : ''}`);
    parts.push(`${username || '…'}@${hostname || '…'}`);
    return parts.join(' ');
  }, [hostname, username, port, jumpHost]);

  const cancelCountryLookup = () => {
    countryRequest.current++;
    setDetecting(false);
  };

  const chooseCountry = (code: string, locked: boolean) => {
    cancelCountryLookup();
    setCountryChoice({ country_code: code, country_locked: locked });
  };

  const handleDetectCountry = async () => {
    if (hostnameErr || country.country_locked) return;
    const request = ++countryRequest.current;
    setDetecting(true);
    setError(null);
    try {
      const code = await onDetectCountry(hostname);
      if (request === countryRequest.current) setCountryChoice({ country_code: code, country_locked: false });
    } catch (err) {
      if (request === countryRequest.current) setError(`Не удалось определить страну: ${errorMessage(err)}`);
    } finally {
      if (request === countryRequest.current) setDetecting(false);
    }
  };

  const handleCreateGroup = async () => {
    const name = newGroupName.trim();
    if (!name || groupBusy) return;
    setGroupBusy(true);
    setError(null);
    try {
      const group = await onCreateGroup(name, newGroupColor);
      setGroup(group.name, group.color);
      setNewGroupOpen(false);
      setNewGroupName('');
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setGroupBusy(false);
    }
  };

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    setTouched(true);
    if (invalid || detecting || groupBusy || submitting) return;
    setSubmitting(true);
    setError(null);
    try {
      await onSubmit({
        ...draft,
        ...country,
        name: draft.name.trim() || hostname,
        hostname,
        username,
        port,
      }, countryChoice !== null);
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/40 p-4 backdrop-blur-sm">
      <div role="dialog" aria-modal="true" aria-labelledby="host-form-title" className="max-h-full w-full max-w-[500px] overflow-y-auto rounded-2xl border border-black/10 bg-white/95 shadow-2xl dark:border-white/10 dark:bg-neutral-900/95">
        <div className="flex items-center justify-between border-b border-black/10 px-5 py-3.5 dark:border-white/10">
          <h2 id="host-form-title" className="text-sm font-semibold">{isEdit ? 'Изменить сервер' : 'Новый сервер'}</h2>
          <button type="button" onClick={onCancel} aria-label="Закрыть" className="rounded-lg p-1.5 text-neutral-400 hover:bg-black/5 dark:hover:bg-white/10">
            <X className="h-4 w-4" />
          </button>
        </div>

        <form onSubmit={handleSubmit} noValidate className="space-y-3.5 p-5">
          <div>
            <label htmlFor="host-name" className={labelClass}>Название</label>
            <input
              id="host-name"
              type="text"
              autoFocus
              value={draft.name}
              onChange={(e) => set('name', e.target.value)}
              placeholder={hostname || 'web-01'}
              className={inputClass(false).replace('font-mono ', '')}
            />
          </div>

          <div className="grid grid-cols-[minmax(0,2fr)_auto_minmax(0,3fr)_5rem] items-start gap-2">
            <div className="min-w-0">
              <label htmlFor="host-username" className={labelClass}>Пользователь</label>
              <input
                id="host-username"
                type="text"
                autoComplete="off"
                spellCheck={false}
                value={draft.username}
                onChange={(e) => set('username', e.target.value)}
                aria-invalid={touched && Boolean(usernameErr)}
                className={inputClass(touched && Boolean(usernameErr))}
              />
              {touched && usernameErr && <p className="mt-1 text-[11px] text-red-600 dark:text-red-400">{usernameErr}</p>}
            </div>
            <span className="mt-7 font-mono text-sm text-neutral-400" aria-hidden>@</span>
            <div className="min-w-0">
              <label htmlFor="host-hostname" className={labelClass}>Адрес</label>
              <input
                id="host-hostname"
                type="text"
                inputMode="url"
                autoComplete="off"
                spellCheck={false}
                value={draft.hostname}
                onChange={(e) => {
                  const value = e.target.value;
                  if (value.trim() !== hostname) {
                    cancelCountryLookup();
                    if (countryChoice && !countryChoice.country_locked) setCountryChoice({ country_code: '', country_locked: false });
                  }
                  set('hostname', value);
                }}
                placeholder="10.0.0.5"
                aria-invalid={touched && Boolean(hostnameErr)}
                className={inputClass(touched && Boolean(hostnameErr))}
              />
              {touched && hostnameErr && <p className="mt-1 text-[11px] text-red-600 dark:text-red-400">{hostnameErr}</p>}
            </div>
            <div className="min-w-0">
              <label htmlFor="host-port" className={labelClass}>Порт</label>
              <input
                id="host-port"
                type="text"
                inputMode="numeric"
                value={portText}
                onChange={(e) => setPortText(e.target.value.replace(/\D/g, '').slice(0, 5))}
                aria-invalid={touched && Boolean(portErr)}
                className={inputClass(touched && Boolean(portErr))}
              />
              {touched && portErr && <p className="mt-1 text-[11px] text-red-600 dark:text-red-400">{portErr}</p>}
            </div>
          </div>

          <div>
            <span className={labelClass}>Группа</span>
            <div role="radiogroup" aria-label="Группа серверов" className="flex flex-wrap gap-1 rounded-lg bg-black/5 p-1 dark:bg-white/5">
              {groups.map((g) => (
                <button
                  key={g.name}
                  type="button"
                  role="radio"
                  aria-checked={draft.env_tag === g.name}
                  onClick={() => setGroup(g.name)}
                  className={`flex items-center justify-center gap-1.5 rounded-md px-2.5 py-1.5 text-xs font-medium transition ${
                    draft.env_tag === g.name
                      ? 'bg-white text-neutral-900 shadow-sm dark:bg-neutral-700 dark:text-white'
                      : 'text-neutral-600 hover:text-neutral-900 dark:text-neutral-400 dark:hover:text-white'
                  }`}
                >
                  <span className="h-2 w-2 rounded-full" style={{ backgroundColor: g.color }} />
                  {g.name}
                </button>
              ))}
              <button
                type="button"
                onClick={() => setNewGroupOpen((open) => !open)}
                className="rounded-md px-2 py-1.5 text-xs font-medium text-blue-600 hover:bg-blue-500/10 dark:text-blue-400"
              >
                + Своя
              </button>
            </div>
            {newGroupOpen && (
              <div className="mt-2 rounded-lg border border-black/10 p-2.5 dark:border-white/10">
                <div className="flex items-center gap-2">
                  <input
                    type="text"
                    autoFocus
                    value={newGroupName}
                    maxLength={40}
                    onChange={(e) => setNewGroupName(e.target.value)}
                    onKeyDown={(e) => {
                      if (e.key === 'Escape') { setNewGroupOpen(false); return; }
                      if (e.key === 'Enter') { e.preventDefault(); void handleCreateGroup(); }
                    }}
                    placeholder="Название группы"
                    className={inputClass(false).replace('font-mono ', '')}
                  />
                  <button
                    type="button"
                    onClick={handleCreateGroup}
                    disabled={groupBusy || !newGroupName.trim()}
                    className="flex shrink-0 items-center gap-1 rounded-lg bg-blue-600 px-3 py-1.5 text-xs font-medium text-white hover:bg-blue-500 disabled:opacity-50"
                  >
                    {groupBusy && <Loader2 className="h-3 w-3 animate-spin" />}
                    Создать
                  </button>
                </div>
                <div className="mt-2 flex flex-wrap items-center gap-1.5">
                  {GROUP_COLORS.map((color) => (
                    <button
                      key={color}
                      type="button"
                      aria-label={`Цвет ${color}`}
                      onClick={() => setNewGroupColor(color)}
                      className={`h-5 w-5 rounded-full border-2 transition ${newGroupColor === color ? 'border-neutral-900 dark:border-white' : 'border-transparent'}`}
                      style={{ backgroundColor: color }}
                    />
                  ))}
                  <button type="button" onClick={() => setNewGroupOpen(false)} className="ml-auto text-[11px] text-neutral-500 hover:underline">
                    Отмена
                  </button>
                </div>
              </div>
            )}
          </div>

          <div>
            <span className={labelClass}>Страна сервера</span>
            <div className="flex flex-wrap items-center gap-2">
              <button
                type="button"
                onClick={() => setCountryPickerOpen(true)}
                className="flex items-center gap-2 rounded-lg border border-black/10 px-2.5 py-1.5 text-xs hover:bg-black/5 dark:border-white/10 dark:hover:bg-white/10"
              >
                <CountryFlag code={country.country_code} placeholder />
                <span>{country.country_code ? countryName(country.country_code) : 'Не определена'}</span>
                {country.country_locked && <Lock className="h-3 w-3 text-neutral-400" aria-label="Выбран вручную" />}
              </button>
              <button
                type="button"
                onClick={handleDetectCountry}
                disabled={detecting || Boolean(hostnameErr) || country.country_locked}
                className="flex items-center gap-1 rounded-lg px-2 py-1.5 text-xs font-medium text-blue-600 hover:bg-blue-500/10 disabled:opacity-50 dark:text-blue-400"
              >
                {detecting ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Sparkles className="h-3.5 w-3.5" />}
                Определить
              </button>
              {country.country_locked && (
                <button
                  type="button"
                  onClick={() => chooseCountry(country.country_code, false)}
                  className="text-[11px] text-neutral-500 hover:underline"
                >
                  Автоматически
                </button>
              )}
            </div>
            <p className="mt-1 text-[11px] text-neutral-500">
              Определяется по IP при подключении. Ручной выбор не переопределяется автоматически.
            </p>
          </div>

          <div className="grid grid-cols-2 gap-2.5">
            <div className="min-w-0">
              <label htmlFor="host-key" className={labelClass}>SSH-ключ</label>
              <select id="host-key" value={draft.key_id} onChange={(e) => set('key_id', e.target.value)} className={selectClass}>
                <option value="">Без ключа</option>
                {keys.map((k) => <option key={k.id} value={k.id}>{k.name}{k.is_default ? ' (по умолчанию)' : ''}</option>)}
              </select>
            </div>
            <div className="min-w-0">
              <label htmlFor="host-jump" className={labelClass}>Через jump-хост</label>
              <select id="host-jump" value={draft.jump_host_id} onChange={(e) => set('jump_host_id', e.target.value)} className={selectClass}>
                <option value="">Напрямую</option>
                {jumpCandidates.map((h) => <option key={h.id} value={h.id}>{h.name}</option>)}
              </select>
            </div>
          </div>

          {!selectedKey && (
            <div className="flex items-start gap-2 rounded-lg border border-amber-500/30 bg-amber-500/10 px-3 py-2 text-xs text-amber-800 dark:text-amber-200">
              <AlertTriangle className="mt-0.5 h-3.5 w-3.5 shrink-0" />
              Без ключа терминал войдёт через ssh-agent или по паролю, но туннели и SFTP работать не будут.
            </div>
          )}

          <div className="rounded-lg border border-black/10 bg-black/[0.03] px-3 py-2 dark:border-white/10 dark:bg-white/5">
            <div className="mb-0.5 text-[10px] font-medium uppercase tracking-wider text-neutral-500">Эквивалент в OpenSSH</div>
            <code className="block break-all font-mono text-xs text-neutral-700 dark:text-neutral-300">{sshPreview}</code>
          </div>

          <label className="flex cursor-pointer items-center gap-2 text-xs">
            <input type="checkbox" checked={draft.is_temporary} onChange={(e) => set('is_temporary', e.target.checked)} />
            Временный — показывать во «Временных» и не экспортировать в ~/.ssh/config
          </label>

          {connectionChanged && runningTunnels > 0 && (
            <p className="text-[11px] text-neutral-500">
              Работающие туннели ({runningTunnels}) будут переподключены с новыми параметрами. Открытые терминалы не затрагиваются.
            </p>
          )}
          {error && <div role="alert" className="rounded-lg border border-red-500/30 bg-red-500/10 px-3 py-2 text-xs text-red-700 dark:text-red-300">{error}</div>}

          <div className="flex justify-end gap-2 pt-1">
            <button type="button" onClick={onCancel} className="rounded-lg px-3.5 py-1.5 text-xs font-medium hover:bg-black/5 dark:hover:bg-white/10">Отмена</button>
            <button type="submit" disabled={submitting || detecting || groupBusy || (touched && invalid)} className="flex items-center gap-1.5 rounded-lg bg-blue-600 px-4 py-1.5 text-xs font-medium text-white hover:bg-blue-500 disabled:opacity-50">
              {submitting && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
              {isEdit ? 'Сохранить' : 'Добавить'}
            </button>
          </div>
        </form>
      </div>

      {countryPickerOpen && (
        <CountryPicker
          code={country.country_code}
          locked={country.country_locked}
          hostName={draft.name || hostname}
          onClose={() => setCountryPickerOpen(false)}
          onPick={(code, locked) => {
            chooseCountry(code, locked);
            setCountryPickerOpen(false);
          }}
        />
      )}
    </div>
  );
};
