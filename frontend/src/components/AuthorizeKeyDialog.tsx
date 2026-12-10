import React, { useState } from 'react';
import { createPortal } from 'react-dom';
import { Check, ClipboardPaste, Copy, Laptop, Loader2, X } from 'lucide-react';
import { AuthorizeOtherKey } from '../../wailsjs/go/app/App';
import { ClipboardGetText, ClipboardSetText } from '../../wailsjs/runtime/runtime';
import { Host } from '../types/ssh';
import { useEscape } from '../hooks/useEscape';

interface AuthorizeKeyDialogProps {
  host: Host;
  onClose: () => void;
}

/** Адрес для Smart Paste на втором компьютере: user@host или user@host:port. */
export const loginTarget = (username: string, hostname: string, port: number) =>
  `${username}@${hostname}${port && port !== 22 ? `:${port}` : ''}`;

const PUB_RE = /^(ssh-|ecdsa-|sk-)/;

/**
 * Добавить на сервер открытый ключ другого компьютера: этот компьютер входит
 * по своему ключу и дописывает вставленную строку .pub в authorized_keys того
 * же пользователя. Для серверов, где вход по паролю выключен.
 */
export const AuthorizeKeyDialog: React.FC<AuthorizeKeyDialogProps> = ({ host, onClose }) => {
  const [pub, setPub] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [done, setDone] = useState<{ already: boolean; target: string } | null>(null);
  const [copied, setCopied] = useState(false);

  useEscape(onClose, !busy);

  const paste = async () => {
    setError(null);
    try {
      const text = (await ClipboardGetText()).trim();
      if (!text) {
        setError('Буфер обмена пуст: на втором компьютере скопируйте .pub ключа.');
        return;
      }
      setPub(text);
    } catch {
      setError('Не удалось прочитать буфер обмена — вставьте строку вручную (Ctrl+V).');
    }
  };

  const submit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!pub.trim() || busy) return;
    setBusy(true);
    setError(null);
    try {
      const res = await AuthorizeOtherKey(host.id, pub);
      setDone({ already: res.already_present, target: loginTarget(res.username, res.hostname, res.port) });
    } catch (err: unknown) {
      setError(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  };

  const copyTarget = async () => {
    if (!done) return;
    await ClipboardSetText(done.target);
    setCopied(true);
    setTimeout(() => setCopied(false), 1500);
  };

  const looksLikePub = PUB_RE.test(pub.trim());

  return createPortal(
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/40 p-4 backdrop-blur-sm">
      <div role="dialog" aria-modal="true" aria-labelledby="authorize-key-title" className="w-full max-w-[500px] overflow-hidden rounded-2xl border border-black/10 bg-white/95 text-neutral-900 shadow-2xl dark:border-white/10 dark:bg-neutral-900/95 dark:text-neutral-100">
        <div className="flex items-center justify-between border-b border-black/10 px-5 py-3.5 dark:border-white/10">
          <h2 id="authorize-key-title" className="flex min-w-0 items-center gap-2 text-sm font-semibold">
            <Laptop className="h-4 w-4 shrink-0 text-blue-600 dark:text-blue-400" />
            <span className="truncate">Ключ другого компьютера на «{host.name}»</span>
          </h2>
          <button type="button" onClick={onClose} disabled={busy} aria-label="Закрыть" className="rounded-lg p-1.5 text-neutral-400 hover:bg-black/5 disabled:opacity-50 dark:hover:bg-white/10">
            <X className="h-4 w-4" />
          </button>
        </div>

        {done ? (
          <div className="space-y-3.5 p-5 text-xs leading-relaxed">
            <p className="flex items-start gap-2 rounded-lg bg-emerald-500/10 px-3 py-2 text-emerald-800 dark:text-emerald-200">
              <Check className="mt-0.5 h-3.5 w-3.5 shrink-0" />
              {done.already
                ? <>Этот ключ уже был у <span className="font-mono">{host.username}</span> — второй компьютер может входить.</>
                : <>Ключ добавлен пользователю <span className="font-mono">{host.username}</span>. Второй компьютер теперь может входить по нему.</>}
            </p>
            <div>
              <p className="mb-1.5 text-neutral-600 dark:text-neutral-400">
                На втором компьютере вставьте адрес в строку поиска серверов (Smart Paste) и выберите тот же ключ — или создайте сервер вручную:
              </p>
              <div className="flex items-center gap-2">
                <code className="min-w-0 flex-1 select-all truncate rounded-lg bg-black/[0.04] px-3 py-1.5 font-mono text-sm dark:bg-white/5">{done.target}</code>
                <button type="button" onClick={copyTarget} className="flex shrink-0 items-center gap-1.5 rounded-lg border border-black/10 px-2.5 py-1.5 font-medium hover:bg-black/5 dark:border-white/10 dark:hover:bg-white/10">
                  {copied ? <><Check className="h-3.5 w-3.5 text-emerald-500" /> Скопировано</> : <><Copy className="h-3.5 w-3.5" /> Копировать</>}
                </button>
              </div>
            </div>
            <div className="flex justify-end">
              <button type="button" onClick={onClose} autoFocus className="rounded-lg bg-blue-600 px-4 py-1.5 text-sm font-medium text-white hover:bg-blue-500">Готово</button>
            </div>
          </div>
        ) : (
          <form onSubmit={submit} className="space-y-3.5 p-5">
            <ol className="list-decimal space-y-1 pl-4 text-xs leading-relaxed text-neutral-600 dark:text-neutral-400">
              <li>На втором компьютере: «Ключи» → кнопка <span className="font-medium">.pub</span> у нужного ключа (или кнопка «Скопировать .pub» в ошибке One-Click Bootstrap).</li>
              <li>Перешлите строку сюда любым способом — мессенджер, почта: открытый ключ не секрет.</li>
              <li>Вставьте её ниже. Приложение войдёт как <span className="font-mono text-neutral-800 dark:text-neutral-200">{host.username}</span> по ключу этого компьютера и добавит строку в <span className="font-mono">~/.ssh/authorized_keys</span>.</li>
            </ol>

            <div>
              <div className="mb-1 flex items-center justify-between">
                <label htmlFor="authorize-pub" className="text-xs font-medium text-neutral-600 dark:text-neutral-400">Открытый ключ (.pub)</label>
                <button type="button" onClick={paste} className="flex items-center gap-1 rounded px-1.5 py-0.5 text-[11px] font-medium text-blue-600 hover:bg-blue-500/10 dark:text-blue-400">
                  <ClipboardPaste className="h-3 w-3" /> Вставить из буфера
                </button>
              </div>
              <textarea
                id="authorize-pub"
                rows={4}
                autoFocus
                spellCheck={false}
                value={pub}
                onChange={(e) => setPub(e.target.value)}
                placeholder="ssh-ed25519 AAAAC3Nza… имя-ключа"
                className="w-full resize-none break-all rounded-lg border border-black/10 bg-black/[0.03] px-3 py-2 font-mono text-[11px] outline-none focus:border-blue-500 dark:border-white/10 dark:bg-white/5 dark:text-white"
              />
              {pub.trim() && !looksLikePub && !error && (
                <p className="mt-1 text-[11px] text-amber-700 dark:text-amber-300">Строка .pub начинается с ssh-ed25519, ssh-rsa или ecdsa-sha2-…</p>
              )}
            </div>

            {error && <p className="rounded-lg bg-red-500/10 px-3 py-2 text-xs text-red-700 dark:text-red-300">{error}</p>}

            <div className="flex justify-end gap-2">
              <button type="button" onClick={onClose} disabled={busy} className="rounded-lg px-3 py-1.5 text-sm text-neutral-600 hover:bg-black/5 disabled:opacity-50 dark:text-neutral-300 dark:hover:bg-white/10">Отмена</button>
              <button type="submit" disabled={busy || !pub.trim()} className="flex items-center gap-1.5 rounded-lg bg-blue-600 px-4 py-1.5 text-sm font-medium text-white hover:bg-blue-500 disabled:opacity-50">
                {busy && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
                Добавить ключ
              </button>
            </div>
          </form>
        )}
      </div>
    </div>,
    document.body
  );
};
