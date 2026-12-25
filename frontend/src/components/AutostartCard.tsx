import React, { useEffect, useState } from 'react';
import { Loader2 } from 'lucide-react';
import { GetAutostart, SetAutostart } from '../../wailsjs/go/app/App';

/** Настройка «Запускать при входе в систему». Состояние берётся из ОС. */
export const AutostartCard: React.FC = () => {
  const [enabled, setEnabled] = useState<boolean | null>(null);
  const [inTray, setInTray] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    GetAutostart()
      .then((s) => { setEnabled(s.enabled); setInTray(s.starts_in_tray); })
      .catch((e: unknown) => { setEnabled(false); setError(e instanceof Error ? e.message : String(e)); });
  }, []);

  const toggle = async (on: boolean) => {
    setBusy(true);
    setError(null);
    try {
      const s = await SetAutostart(on);
      setEnabled(s.enabled);
      setInTray(s.starts_in_tray);
    } catch (e: unknown) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="rounded-xl border border-black/10 bg-white/65 p-4 backdrop-blur-md dark:border-white/10 dark:bg-neutral-900/60">
      <div className="text-sm font-medium">Автозагрузка</div>
      <p className="mt-1 text-xs text-neutral-500">
        {inTray
          ? 'При входе в систему приложение запускается свёрнутым в трей: туннели с отметкой «Авто» поднимаются сами, окно открывается значком в трее.'
          : 'При входе в систему приложение запускается само: туннели с отметкой «Авто» поднимаются сразу.'}
      </p>
      <label className="mt-3 flex cursor-pointer items-center gap-2 text-xs">
        <input
          type="checkbox"
          checked={Boolean(enabled)}
          disabled={enabled === null || busy}
          onChange={(e) => toggle(e.target.checked)}
        />
        Запускать при входе в систему
        {busy && <Loader2 className="h-3 w-3 animate-spin text-neutral-400" />}
      </label>
      {error && <p className="mt-2 text-xs text-red-600 dark:text-red-400">{error}</p>}
    </div>
  );
};
