import React from 'react';
import { Globe } from 'lucide-react';
import { countryName } from '../utils/countries';

// Все флаги — локальные SVG из flag-icons: одинаково выглядят на Windows,
// macOS и Linux и не требуют ни эмодзи-шрифта, ни сети.
const FLAGS = import.meta.glob('../../node_modules/flag-icons/flags/4x3/[a-z][a-z].svg', {
  eager: true,
  query: '?url',
  import: 'default',
}) as Record<string, string>;

function flagUrl(code: string): string | undefined {
  const key = code.trim().toLowerCase();
  if (!/^[a-z]{2}$/.test(key)) return undefined;
  return FLAGS[`../../node_modules/flag-icons/flags/4x3/${key}.svg`];
}

interface CountryFlagProps {
  code?: string;
  className?: string;
  /** Показывать глобус, если страна ещё не определена. */
  placeholder?: boolean;
}

export const CountryFlag: React.FC<CountryFlagProps> = ({ code, className = '', placeholder = false }) => {
  const url = code ? flagUrl(code) : undefined;
  if (!url) {
    if (!placeholder) return null;
    return <Globe className={`h-3.5 w-3.5 shrink-0 text-neutral-400 dark:text-neutral-500 ${className}`} aria-hidden />;
  }
  return (
    <span className={`inline-flex h-3.5 w-5 shrink-0 overflow-hidden ${className}`}>
      <img src={url} alt={countryName(code!)} title={countryName(code!)} draggable={false} className="h-full w-full object-cover" />
    </span>
  );
};
