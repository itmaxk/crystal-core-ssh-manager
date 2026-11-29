import React, { useMemo, useState } from 'react';
import { Check, Search, Sparkles, X } from 'lucide-react';
import { useEscape } from '../hooks/useEscape';
import { COUNTRIES, countryName } from '../utils/countries';
import { CountryFlag } from './CountryFlag';

interface CountryPickerProps {
  code: string;
  locked: boolean;
  /** Кому принадлежит флаг — для заголовка окна. */
  hostName?: string;
  onClose: () => void;
  /** locked=false — вернуть автоматическое определение при подключении. */
  onPick: (code: string, locked: boolean) => void;
}

export const CountryPicker: React.FC<CountryPickerProps> = ({ code, locked, hostName, onClose, onPick }) => {
  const [query, setQuery] = useState('');
  useEscape(onClose);

  const found = useMemo(() => {
    const q = query.trim().toLowerCase();
    if (!q) return COUNTRIES;
    return COUNTRIES.filter((c) => c.name.toLowerCase().includes(q) || c.code.toLowerCase().includes(q));
  }, [query]);

  const current = code ? { code: code.toUpperCase(), name: countryName(code) } : null;
  const missingCurrent = current && !COUNTRIES.some((c) => c.code === current.code);

  return (
    <div className="fixed inset-0 z-[70] flex items-center justify-center bg-black/40 p-4 backdrop-blur-sm" onMouseDown={onClose}>
      <div
        role="dialog"
        aria-modal="true"
        aria-labelledby="country-picker-title"
        onMouseDown={(e) => e.stopPropagation()}
        className="flex max-h-full w-full max-w-sm flex-col overflow-hidden rounded-2xl border border-black/10 bg-white/95 shadow-2xl dark:border-white/10 dark:bg-neutral-900/95"
      >
        <div className="flex items-center justify-between border-b border-black/10 px-4 py-3 dark:border-white/10">
          <div className="min-w-0">
            <h2 id="country-picker-title" className="truncate text-sm font-semibold">Флаг страны</h2>
            {hostName && <p className="truncate text-[11px] text-neutral-500">{hostName}</p>}
          </div>
          <button type="button" onClick={onClose} aria-label="Закрыть" className="rounded-lg p-1.5 text-neutral-400 hover:bg-black/5 dark:hover:bg-white/10">
            <X className="h-4 w-4" />
          </button>
        </div>

        <div className="border-b border-black/10 p-2.5 dark:border-white/10">
          <button
            type="button"
            onClick={() => onPick(code, false)}
            className={`flex w-full items-center gap-2 rounded-lg px-2.5 py-2 text-left text-xs transition ${
              locked ? 'hover:bg-black/5 dark:hover:bg-white/10' : 'bg-blue-500/10 text-blue-700 dark:text-blue-300'
            }`}
          >
            <Sparkles className="h-4 w-4 shrink-0" />
            <span className="flex-1">
              <span className="block font-medium">Определять автоматически</span>
              <span className="block text-[11px] text-neutral-500">При подключении по IP сервера</span>
            </span>
            {!locked && <Check className="h-4 w-4 shrink-0" />}
          </button>
        </div>

        <div className="border-b border-black/10 p-2.5 dark:border-white/10">
          <div className="relative">
            <Search className="pointer-events-none absolute left-2.5 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-neutral-400" />
            <input
              autoFocus
              type="text"
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              placeholder="Страна или код (ES)"
              className="w-full rounded-lg border border-black/10 bg-black/[0.03] py-1.5 pl-8 pr-2.5 text-xs outline-none focus:border-blue-500 dark:border-white/10 dark:bg-neutral-800 dark:text-white"
            />
          </div>
        </div>

        <div className="min-h-0 flex-1 overflow-y-auto p-1.5">
          {missingCurrent && current && (
            <button
              type="button"
              onClick={() => onPick(current.code, true)}
              className="flex w-full items-center gap-2.5 rounded-lg px-2.5 py-1.5 text-left text-xs hover:bg-black/5 dark:hover:bg-white/10"
            >
              <CountryFlag code={current.code} className="w-5" />
              <span className="flex-1 truncate">{current.name}</span>
              <span className="font-mono text-[10px] text-neutral-500">{current.code}</span>
            </button>
          )}
          {found.length === 0 ? (
            <p className="px-3 py-6 text-center text-xs text-neutral-500">Страна не найдена</p>
          ) : (
            found.map((c) => {
              const active = locked && current?.code === c.code;
              return (
                <button
                  key={c.code}
                  type="button"
                  onClick={() => onPick(c.code, true)}
                  className={`flex w-full items-center gap-2.5 rounded-lg px-2.5 py-1.5 text-left text-xs transition ${
                    active ? 'bg-blue-500/10 text-blue-700 dark:text-blue-300' : 'hover:bg-black/5 dark:hover:bg-white/10'
                  }`}
                >
                  <CountryFlag code={c.code} className="w-5 shrink-0" />
                  <span className="flex-1 truncate">{c.name}</span>
                  <span className="font-mono text-[10px] text-neutral-500">{c.code}</span>
                  {active && <Check className="h-3.5 w-3.5 shrink-0" />}
                </button>
              );
            })
          )}
        </div>

        {locked && (
          <p className="border-t border-black/10 px-3 py-2 text-[11px] text-neutral-500 dark:border-white/10">
            Флаг выбран вручную и не будет меняться при подключении.
          </p>
        )}
      </div>
    </div>
  );
};
