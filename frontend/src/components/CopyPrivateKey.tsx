import React, { useEffect, useRef, useState } from 'react';
import { createPortal } from 'react-dom';
import { AlertTriangle, KeyRound, MoreHorizontal, X } from 'lucide-react';
import { SSHKey } from '../types/ssh';
import { useEscape } from '../hooks/useEscape';
import { useSSHStore } from '../store/useSSHStore';
import { SecretCopyButton } from './SecretCopy';

/**
 * Меню «⋯» карточки ключа с копированием приватного ключа. Пункт спрятан в
 * меню, чтобы его не перепутали с кнопкой «.pub». Пока ключ лежит в буфере,
 * вместо меню показывается кнопка «Очистить» с отсчётом.
 */
export const KeyMoreMenu: React.FC<{ sshKey: SSHKey }> = ({ sshKey }) => {
  const inClipboard = useSSHStore((s) => s.secretClip?.source === `private:${sshKey.id}`);
  const buttonRef = useRef<HTMLButtonElement>(null);
  const [menuPos, setMenuPos] = useState<{ top: number; right: number } | null>(null);
  const [dialogOpen, setDialogOpen] = useState(false);
  const closeMenu = () => setMenuPos(null);

  useEscape(() => { closeMenu(); buttonRef.current?.focus(); }, menuPos !== null);

  // Меню привязано к координатам кнопки, поэтому при прокрутке закрывается.
  useEffect(() => {
    if (!menuPos) return;
    window.addEventListener('scroll', closeMenu, true);
    window.addEventListener('resize', closeMenu);
    return () => {
      window.removeEventListener('scroll', closeMenu, true);
      window.removeEventListener('resize', closeMenu);
    };
  }, [menuPos]);

  const openMenu = () => {
    const r = buttonRef.current?.getBoundingClientRect();
    if (!r) return;
    // У нижнего края окна открываем меню вверх.
    const top = r.bottom + 48 > window.innerHeight ? r.top - 44 : r.bottom + 4;
    setMenuPos({ top, right: window.innerWidth - r.right });
  };

  return (
    <>
      {inClipboard ? (
        <SecretCopyButton source={{ kind: 'private', id: sshKey.id }} label="Приватный" title="Скопировать приватный ключ" />
      ) : (
        <button ref={buttonRef} type="button" onClick={() => (menuPos ? closeMenu() : openMenu())} aria-haspopup="menu" aria-expanded={menuPos !== null} aria-label={`Ещё действия с ключом «${sshKey.name}»`} title="Ещё" className="rounded-lg p-1.5 text-neutral-500 hover:bg-black/5 dark:hover:bg-white/10">
          <MoreHorizontal className="h-3.5 w-3.5" />
        </button>
      )}
      {menuPos && createPortal(
        <div className="fixed inset-0 z-40" onClick={closeMenu}>
          <div role="menu" style={menuPos} className="absolute rounded-lg border border-black/10 bg-white p-1 text-neutral-800 shadow-xl dark:border-white/10 dark:bg-neutral-900 dark:text-neutral-100">
            <button type="button" role="menuitem" autoFocus onClick={() => setDialogOpen(true)} className="flex items-center gap-2 whitespace-nowrap rounded-md px-2.5 py-1.5 text-xs hover:bg-black/5 dark:hover:bg-white/10">
              <KeyRound className="h-3.5 w-3.5 text-amber-500" /> Скопировать приватный ключ…
            </button>
          </div>
        </div>,
        document.body,
      )}
      {dialogOpen && <CopyPrivateKeyDialog sshKey={sshKey} onClose={() => setDialogOpen(false)} />}
    </>
  );
};

const CopyPrivateKeyDialog: React.FC<{ sshKey: SSHKey; onClose: () => void }> = ({ sshKey, onClose }) => {
  const copySecret = useSSHStore((s) => s.copySecret);
  const [accepted, setAccepted] = useState(false);
  const [busy, setBusy] = useState(false);
  const encrypted = !!sshKey.has_passphrase;

  useEscape(onClose, !busy);

  const copy = async () => {
    setBusy(true);
    await copySecret({ kind: 'private', id: sshKey.id }); // ошибку покажет сам store
    onClose();
  };

  return createPortal(
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/40 p-4 backdrop-blur-sm">
      <div role="dialog" aria-modal="true" aria-labelledby="copy-private-title" className="w-full max-w-[460px] overflow-hidden rounded-2xl border border-black/10 bg-white/95 text-neutral-900 shadow-2xl dark:border-white/10 dark:bg-neutral-900/95 dark:text-neutral-100">
        <div className="flex items-center justify-between border-b border-black/10 px-5 py-3.5 dark:border-white/10">
          <h2 id="copy-private-title" className="min-w-0 truncate text-sm font-semibold">Скопировать приватный ключ «{sshKey.name}»?</h2>
          <button type="button" onClick={onClose} disabled={busy} aria-label="Закрыть" className="rounded-lg p-1.5 text-neutral-400 hover:bg-black/5 disabled:opacity-50 dark:hover:bg-white/10">
            <X className="h-4 w-4" />
          </button>
        </div>
        <div className="space-y-3.5 p-5 text-xs leading-relaxed">
          <p className={`flex items-start gap-2 rounded-lg border px-3 py-2 ${encrypted
            ? 'border-amber-500/30 bg-amber-500/10 text-amber-800 dark:text-amber-200'
            : 'border-red-500/30 bg-red-500/10 text-red-700 dark:text-red-300'}`}>
            <AlertTriangle className="mt-0.5 h-3.5 w-3.5 shrink-0" />
            <span>
              {encrypted
                ? 'Ключ будет скопирован зашифрованным: для входа понадобится его парольная фраза. Не храните и не отправляйте их вместе.'
                : 'У ключа нет парольной фразы. Любой, кто его получит, сразу сможет войти на все серверы, где он установлен.'}
            </span>
          </p>
          <p className="text-neutral-600 dark:text-neutral-400">
            Буфер очистится через 15 секунд, но до этого ключ может прочитать любая ваша программа, а менеджер буфера обмена — сохранить в истории.
            Для другого компьютера безопаснее создать там отдельный ключ. На серверы копируют только открытый ключ (.pub).
          </p>
          {!encrypted && (
            <label className="flex cursor-pointer items-center gap-2">
              <input type="checkbox" checked={accepted} onChange={(e) => setAccepted(e.target.checked)} /> Понимаю, что этот ключ ничем не защищён
            </label>
          )}
          <div className="flex justify-end gap-2 pt-1">
            <button type="button" onClick={onClose} disabled={busy} autoFocus className="rounded-lg px-3.5 py-1.5 font-medium hover:bg-black/5 dark:hover:bg-white/10">Отмена</button>
            <button type="button" onClick={copy} disabled={busy || (!encrypted && !accepted)} className="rounded-lg bg-red-600 px-4 py-1.5 font-medium text-white hover:bg-red-500 disabled:opacity-50">
              Скопировать на 15 секунд
            </button>
          </div>
        </div>
      </div>
    </div>,
    document.body,
  );
};
