import React, { useState } from 'react';
import { createPortal } from 'react-dom';
import { Eye, EyeOff, Loader2, UserPlus, X } from 'lucide-react';
import { TransferKeyToUser } from '../../wailsjs/go/app/App';
import { Host } from '../types/ssh';
import { useEscape } from '../hooks/useEscape';

interface TransferKeyDialogProps {
  host: Host;
  keyName?: string;
  onClose: () => void;
  /** После успешного переноса: текст для уведомления, сервер мог переключиться. */
  onDone: (message: string) => void;
}

const inputClass = 'w-full rounded-lg border border-black/10 bg-black/[0.03] px-3 py-1.5 text-sm outline-none focus:border-blue-500 dark:border-white/10 dark:bg-white/5 dark:text-white';

/**
 * Перенос ключа сервера другому пользователю: например, перед тем как закрыть
 * вход под root. Вход текущим пользователем по ключу, запись от root или
 * через sudo, проверка входа под новым пользователем.
 */
export const TransferKeyDialog: React.FC<TransferKeyDialogProps> = ({ host, keyName, onClose, onDone }) => {
  const [target, setTarget] = useState('');
  const [sudoPassword, setSudoPassword] = useState('');
  const [showSudo, setShowSudo] = useState(false);
  const [switchHost, setSwitchHost] = useState(true);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const isRoot = host.username === 'root';
  const user = target.trim();

  useEscape(onClose, !busy);

  const submit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!user || busy) return;
    setBusy(true);
    setError(null);
    try {
      const res = await TransferKeyToUser({ host_id: host.id, target_user: user, sudo_password: sudoPassword, switch_host: switchHost });
      setSudoPassword('');
      const what = res.source_rejected
        ? `Под «${host.username}» сервер уже не пускает (вход закрыт), но у «${user}» этот ключ есть и вход по нему работает`
        : res.key_already_present ? `Ключ у «${user}» уже был, вход по нему проверен` : `Ключ перенесён пользователю «${user}», вход проверен`;
      const also = res.also_switched?.length ? ` Также переключены: ${res.also_switched.map((n) => `«${n}»`).join(', ')}.` : '';
      onDone(switchHost ? `${what}. Сервер «${host.name}» теперь входит как ${user}.${also}` : `${what}.`);
    } catch (err: unknown) {
      setSudoPassword('');
      setError(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  };

  return createPortal(
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/40 p-4 backdrop-blur-sm">
      <div role="dialog" aria-modal="true" aria-labelledby="transfer-key-title" className="w-full max-w-[460px] overflow-hidden rounded-2xl border border-black/10 bg-white/95 text-neutral-900 shadow-2xl dark:border-white/10 dark:bg-neutral-900/95 dark:text-neutral-100">
        <div className="flex items-center justify-between border-b border-black/10 px-5 py-3.5 dark:border-white/10">
          <h2 id="transfer-key-title" className="flex min-w-0 items-center gap-2 text-sm font-semibold">
            <UserPlus className="h-4 w-4 shrink-0 text-blue-600 dark:text-blue-400" />
            <span className="truncate">Перенести ключ на «{host.name}»</span>
          </h2>
          <button type="button" onClick={onClose} disabled={busy} aria-label="Закрыть" className="rounded-lg p-1.5 text-neutral-400 hover:bg-black/5 disabled:opacity-50 dark:hover:bg-white/10">
            <X className="h-4 w-4" />
          </button>
        </div>

        <form onSubmit={submit} className="space-y-3.5 p-5">
          <p className="text-xs leading-relaxed text-neutral-600 dark:text-neutral-400">
            Ключ{keyName ? <> «{keyName}»</> : null}, по которому сервер входит как{' '}
            <span className="font-mono text-neutral-800 dark:text-neutral-200">{host.username}</span>, будет добавлен в{' '}
            <span className="font-mono">~/.ssh/authorized_keys</span> другого пользователя, затем приложение проверит вход под ним. Вход под{' '}
            <span className="font-mono">{host.username}</span> не меняется — закрыть его можно после.
          </p>

          <div>
            <label htmlFor="transfer-target" className="mb-1 block text-xs font-medium text-neutral-600 dark:text-neutral-400">Новый пользователь</label>
            <input id="transfer-target" type="text" required autoFocus value={target} onChange={(e) => setTarget(e.target.value)} placeholder="deploy" className={`${inputClass} font-mono`} />
            <p className="mt-1 text-[11px] text-neutral-500">Пользователь должен уже существовать на сервере (adduser).</p>
          </div>

          {!isRoot && (
            <div>
              <label htmlFor="transfer-sudo" className="mb-1 block text-xs font-medium text-neutral-600 dark:text-neutral-400">Пароль sudo для «{host.username}»</label>
              <div className="relative">
                <input id="transfer-sudo" type={showSudo ? 'text' : 'password'} autoComplete="off" value={sudoPassword} onChange={(e) => setSudoPassword(e.target.value)} placeholder="Пусто, если sudo без пароля" className={`${inputClass} pr-9`} />
                <button type="button" onClick={() => setShowSudo((v) => !v)} aria-label={showSudo ? 'Скрыть пароль' : 'Показать пароль'} className="absolute right-2.5 top-1/2 -translate-y-1/2 text-neutral-400">
                  {showSudo ? <EyeOff className="h-4 w-4" /> : <Eye className="h-4 w-4" />}
                </button>
              </div>
              <p className="mt-1 text-[11px] text-neutral-500">Записать ключ в чужую домашнюю папку можно только с правами root. Пароль не сохраняется.</p>
            </div>
          )}

          <label className="flex cursor-pointer items-center gap-2 text-xs">
            <input type="checkbox" checked={switchHost} onChange={(e) => setSwitchHost(e.target.checked)} />
            Переключить сервер на {user ? <span className="font-mono">{user}</span> : 'этого пользователя'} (терминал и туннели)
          </label>

          {error && (
            <div role="alert" className="break-words rounded-lg border border-red-500/30 bg-red-500/10 px-3 py-2 text-xs text-red-700 dark:text-red-300">{error}</div>
          )}

          <div className="flex justify-end gap-2 pt-1">
            <button type="button" onClick={onClose} disabled={busy} className="rounded-lg px-3.5 py-1.5 text-xs font-medium hover:bg-black/5 disabled:opacity-50 dark:hover:bg-white/10">Отмена</button>
            <button type="submit" disabled={busy || !user} className="flex items-center gap-1.5 rounded-lg bg-blue-600 px-4 py-1.5 text-xs font-medium text-white hover:bg-blue-500 disabled:opacity-50">
              {busy && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
              {busy ? 'Перенос…' : 'Перенести и проверить'}
            </button>
          </div>
        </form>
      </div>
    </div>,
    document.body
  );
};
