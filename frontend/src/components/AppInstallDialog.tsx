import React, { useState } from 'react';
import { createPortal } from 'react-dom';
import { AlertTriangle, AppWindow, Check, Copy, Download, Loader2, Play, X } from 'lucide-react';
import { Host } from '../types/ssh';
import { useEscape } from '../hooks/useEscape';

// Имена скриптов из internal/cli/scripts.go.
export const APP_INSTALL_SCRIPT = 'app-install';
export const APP_LAUNCH_SCRIPT = 'app-launch';

/** Команда для терминала рабочего стола сервера. */
export const APP_OPEN_COMMAND = '~/.local/bin/CrystalCoreSSHManager &';

interface AppInstallDialogProps {
  host: Host;
  onCancel: () => void;
  onRunScript: (script: string) => Promise<boolean>;
}

const SECTION = 'space-y-2.5 rounded-xl border border-black/10 p-3.5 dark:border-white/10';
const NOTE = 'list-disc space-y-1 pl-4 text-[11px] text-neutral-600 dark:text-neutral-400';

export const AppInstallDialog: React.FC<AppInstallDialogProps> = ({ host, onCancel, onRunScript }) => {
  const [busy, setBusy] = useState<string | null>(null);
  const [copied, setCopied] = useState(false);
  useEscape(onCancel, busy === null);
  const prod = host.env_tag === 'prod';

  const run = async (script: string) => {
    setBusy(script);
    const ok = await onRunScript(script);
    setBusy(null);
    if (ok) onCancel();
  };

  const copy = async () => {
    await navigator.clipboard.writeText(APP_OPEN_COMMAND);
    setCopied(true);
    setTimeout(() => setCopied(false), 2000);
  };

  return createPortal(
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/40 p-4 backdrop-blur-sm">
      <div role="dialog" aria-modal="true" aria-labelledby="app-install-title" className="max-h-full w-full max-w-[540px] overflow-y-auto rounded-2xl border border-black/10 bg-white/95 shadow-2xl text-neutral-900 dark:text-neutral-100 dark:border-white/10 dark:bg-neutral-900/95">
        <div className="flex items-center justify-between border-b border-black/10 px-5 py-3.5 dark:border-white/10">
          <h2 id="app-install-title" className="flex min-w-0 items-center gap-2 text-sm font-semibold">
            <AppWindow className="h-4 w-4 shrink-0 text-blue-600 dark:text-blue-400" />
            <span className="truncate">Crystal-Core на «{host.name}»</span>
          </h2>
          <button type="button" onClick={onCancel} disabled={busy !== null} aria-label="Закрыть" className="rounded-lg p-1.5 text-neutral-400 hover:bg-black/5 disabled:opacity-50 dark:hover:bg-white/10">
            <X className="h-4 w-4" />
          </button>
        </div>

        <div className="space-y-3.5 p-5">
          <p className="text-xs text-neutral-600 dark:text-neutral-400">
            Crystal-Core SSH Manager ставится на сервер{' '}
            <span className="font-mono text-neutral-800 dark:text-neutral-200">{host.username}@{host.hostname}</span>{' '}
            и открывается на его рабочем столе (RDP / xrdp). Нужен Ubuntu 22.04+ или Debian 12+, amd64 или arm64.
          </p>

          <section className={SECTION} aria-labelledby="app-install-step">
            <h3 id="app-install-step" className="text-xs font-semibold">1. Установка</h3>
            <ul className={NOTE}>
              <li>Скачивается последний релиз под архитектуру сервера, контрольная сумма сверяется с <span className="font-mono">SHA256SUMS.txt</span>.</li>
              <li>Если нет WebKitGTK 4.1, он ставится через <span className="font-mono">apt-get</span> (около 200 МБ); <span className="font-mono">sudo</span> спросит пароль в терминале.</li>
              <li>Приложение — в <span className="font-mono">~/.local/bin</span>, плюс ярлык в меню и автозапуск при входе на рабочий стол.</li>
            </ul>
            <div className="flex justify-end">
              <button
                type="button"
                onClick={() => run(APP_INSTALL_SCRIPT)}
                disabled={busy !== null}
                className={`flex items-center gap-1.5 rounded-lg px-3.5 py-1.5 text-xs font-medium text-white disabled:opacity-50 ${prod ? 'bg-[#E81123] hover:bg-red-500' : 'bg-blue-600 hover:bg-blue-500'}`}
              >
                {busy === APP_INSTALL_SCRIPT ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Download className="h-3.5 w-3.5" />}
                Установить в терминале
              </button>
            </div>
          </section>

          <section className={SECTION} aria-labelledby="app-open-step">
            <h3 id="app-open-step" className="text-xs font-semibold">2. Открыть</h3>
            <p className="text-[11px] text-neutral-600 dark:text-neutral-400">
              Кнопка находит открытый рабочий стол этого пользователя и запускает приложение на нём. Если рабочий стол не открыт, сначала подключитесь по RDP.
              В терминале рабочего стола сервера то же самое делает команда:
            </p>
            <div className="flex items-center gap-2 rounded-lg border border-black/10 bg-black/[0.03] py-1.5 pl-3 pr-1.5 dark:border-white/10 dark:bg-white/5">
              <code className="min-w-0 flex-1 truncate font-mono text-[11px] text-neutral-800 dark:text-neutral-200">{APP_OPEN_COMMAND}</code>
              <button type="button" onClick={copy} title="Скопировать команду" aria-label="Скопировать команду" className="rounded-md p-1.5 text-neutral-500 hover:bg-black/5 dark:hover:bg-white/10">
                {copied ? <Check className="h-3.5 w-3.5 text-emerald-600" /> : <Copy className="h-3.5 w-3.5" />}
              </button>
            </div>
            <div className="flex justify-end">
              <button
                type="button"
                onClick={() => run(APP_LAUNCH_SCRIPT)}
                disabled={busy !== null}
                className="flex items-center gap-1.5 rounded-lg border border-black/10 px-3.5 py-1.5 text-xs font-medium hover:bg-black/5 disabled:opacity-50 dark:border-white/10 dark:hover:bg-white/10"
              >
                {busy === APP_LAUNCH_SCRIPT ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Play className="h-3.5 w-3.5" />}
                Открыть на рабочем столе сервера
              </button>
            </div>
          </section>

          {prod && (
            <div className="flex items-start gap-2 rounded-lg border border-red-500/30 bg-red-500/10 px-3 py-2 text-[11px] text-red-700 dark:text-red-300">
              <AlertTriangle className="mt-0.5 h-3.5 w-3.5 shrink-0" />
              <span>Это prod-сервер. Установка добавляет пакеты GTK/WebKit и автозапуск.</span>
            </div>
          )}
        </div>
      </div>
    </div>,
    document.body
  );
};
