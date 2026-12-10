import React, { useEffect, useState } from 'react';
import {
  AlertTriangle, Check, CheckCircle2, Copy, Eye, EyeOff, KeyRound, Laptop, Loader2, ShieldAlert, Terminal, X,
} from 'lucide-react';
import { ClipboardSetText, EventsOn } from '../../wailsjs/runtime/runtime';
import { CancelBootstrap, GenerateKey, ResolveHostKey, RunBootstrap } from '../../wailsjs/go/app/App';
import { EnvTag, Host, HostGroup, ParsedTarget, SSHKey } from '../types/ssh';

type BootstrapStep = 'generate_key' | 'connect_password' | 'deploy_key' | 'verify_key' | 'done';

interface HostKeyInfo {
  hostname: string;
  remote_addr: string;
  key_type: string;
  fingerprint: string;
  /** В known_hosts для хоста записан другой ключ. */
  changed?: boolean;
  recorded_fingerprints?: string[];
}

/** Файл ключа хоста на сервере для типа из SSH-протокола. */
function hostKeyFile(keyType: string): string {
  const kind = keyType === 'ssh-rsa' ? 'rsa' : keyType.startsWith('ecdsa-') ? 'ecdsa' : 'ed25519';
  return `/etc/ssh/ssh_host_${kind}_key.pub`;
}

interface BootstrapModalProps {
  isOpen: boolean;
  keys: SSHKey[];
  groups: HostGroup[];
  initialTarget?: ParsedTarget | null;
  /** Ключ, выбранный при открытии; по умолчанию — создать новый. */
  initialKeyId?: string;
  /**
   * Сервер из списка: адрес берётся из него, а после установки ключ
   * привязывается к этому серверу вместо создания нового.
   */
  host?: Host | null;
  onAssignKey?: (hostId: string, keyId: string) => Promise<void>;
  onConnectHost?: (hostId: string) => void;
  onClose: () => void;
  /** Вызывается, когда Bootstrap создал и сохранил в Key Vault новый ключ. */
  onKeysChanged: () => void;
  onSaveAndConnect: (data: {
    name: string;
    hostname: string;
    port: number;
    username: string;
    key_id: string;
    env_tag: EnvTag;
  }) => void;
}

/** Значение селектора ключа: создать для сервера новый ключ. */
const NEW_KEY = '__new__';

const STEPS: { id: BootstrapStep; label: string }[] = [
  { id: 'generate_key', label: 'Создание нового SSH-ключа' },
  { id: 'connect_password', label: 'Подключение и проверка отпечатка хоста' },
  { id: 'deploy_key', label: 'Установка ключа в ~/.ssh/authorized_keys' },
  { id: 'verify_key', label: 'Верификация входа без пароля' },
  { id: 'done', label: 'Готово к работе' },
];

/**
 * Текст ошибки Bootstrap. Понятные объяснения бэкенд присылает несколькими
 * строками: причина, подсказки «• …» и «Подробности: …» с исходной ошибкой SSH.
 * Однострочная ошибка — техническая, показываем её моноширинным шрифтом.
 */
/**
 * Сервер отклонил пароль: бэкенд начинает объяснение с этой фразы
 * (explainPasswordAuthError в internal/ssh/bootstrap.go).
 */
const isPasswordRejected = (text: string) => text.startsWith('Сервер отклонил пароль');
// Начало ErrPasswordAuthDisabled из internal/ssh/bootstrap.go.
const isPasswordDisabled = (text: string) => text.startsWith('Сервер не принимает вход по паролю');

/** Имя ключа, которого ещё нет в Key Vault: base, base (2), … */
const freeKeyName = (base: string, keys: SSHKey[]) => {
  const names = new Set(keys.map((k) => k.name));
  if (!names.has(base)) return base;
  for (let i = 2; ; i++) if (!names.has(`${base} (${i})`)) return `${base} (${i})`;
};

/**
 * Вход по паролю выключен: ключ этого компьютера добавляют с другого, где
 * вход по ключу уже есть («Добавить ключ другого компьютера» на карточке).
 */
const OtherComputerAccess: React.FC<{
  keys: SSHKey[];
  keyId: string;
  login: string;
  hostName?: string;
  onKeyCreated: (key: SSHKey) => void;
  onFinish: (keyId: string) => Promise<void>;
}> = ({ keys, keyId, login, hostName, onKeyCreated, onFinish }) => {
  const [busy, setBusy] = useState(false);
  const [copied, setCopied] = useState(false);
  const [err, setErr] = useState<string | null>(null);
  const key = keys.find((k) => k.id === keyId);

  const copyPub = async () => {
    setErr(null);
    setBusy(true);
    try {
      let k = key;
      if (!k) {
        // Новый ключ: в Bootstrap он сохраняется только после успеха, здесь
        // он нужен сразу — его .pub передают на другой компьютер.
        const created = await GenerateKey(freeKeyName(login, keys), '', keys.length === 0);
        k = created as unknown as SSHKey;
        onKeyCreated(k);
      }
      if (!k.public_key) throw new Error('у ключа нет открытой части — скопируйте .pub в разделе «Ключи»');
      await ClipboardSetText(k.public_key);
      setCopied(true);
    } catch (e: unknown) {
      setErr(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="mt-3 space-y-2 border-t border-red-500/20 pt-2.5 text-neutral-700 dark:text-neutral-300">
      <div className="flex items-center gap-1.5 font-semibold"><Laptop className="h-3.5 w-3.5" /> Доступ с другого компьютера</div>
      <ol className="list-decimal space-y-1.5 pl-4 leading-relaxed">
        <li>
          <div className="flex flex-wrap items-center gap-2">
            <span>{key ? <>Скопируйте открытый ключ «{key.name}»:</> : 'Создайте ключ для этого компьютера и скопируйте его:'}</span>
            <button type="button" onClick={copyPub} disabled={busy} className="flex items-center gap-1 rounded-md border border-black/10 bg-white/80 px-2 py-0.5 font-medium text-neutral-800 hover:bg-white disabled:opacity-60 dark:border-white/10 dark:bg-white/10 dark:text-neutral-100">
              {busy ? <Loader2 className="h-3 w-3 animate-spin" /> : copied ? <Check className="h-3 w-3 text-emerald-500" /> : <Copy className="h-3 w-3" />}
              {copied ? 'Скопировано' : key ? 'Скопировать .pub' : 'Создать и скопировать .pub'}
            </button>
          </div>
        </li>
        <li>Перешлите строку на компьютер, где вход уже работает (мессенджер, почта — открытый ключ не секрет).</li>
        <li>Там на карточке сервера нажмите значок ноутбука «Добавить ключ другого компьютера» и вставьте строку.</li>
      </ol>
      {err && <p className="text-red-700 dark:text-red-300">{err}</p>}
      {(key || copied) && (
        <button
          type="button"
          disabled={busy}
          onClick={async () => {
            setErr(null);
            setBusy(true);
            try { await onFinish(keyId); } catch (e: unknown) { setErr(e instanceof Error ? e.message : String(e)); } finally { setBusy(false); }
          }}
          className="flex w-full items-center justify-center gap-2 rounded-lg bg-emerald-600 py-1.5 font-semibold text-white hover:bg-emerald-500 disabled:opacity-60"
        >
          <Terminal className="h-3.5 w-3.5" />
          {hostName ? `Ключ добавлен — привязать к «${hostName}» и подключиться` : 'Ключ добавлен — сохранить сервер и подключиться'}
        </button>
      )}
    </div>
  );
};

const BootstrapError: React.FC<{ text: string }> = ({ text }) => {
  const lines = text.split('\n').filter(Boolean);
  if (lines.length < 2) {
    return <div className="mt-1 break-words font-mono text-[11px]">{text}</div>;
  }
  const hints = lines.slice(1).filter((l) => l.startsWith('• ')).map((l) => l.slice(2));
  const details = lines.find((l) => l.startsWith('Подробности: '));
  return (
    <div className="mt-1 space-y-1.5">
      <p className="leading-relaxed">{lines[0]}</p>
      {hints.length > 0 && (
        <ul className="list-disc space-y-1 pl-4 leading-relaxed text-neutral-700 dark:text-neutral-300">
          {hints.map((h) => <li key={h} className="select-text break-words">{h}</li>)}
        </ul>
      )}
      {details && <div className="break-words font-mono text-[10px] opacity-70">{details}</div>}
    </div>
  );
};

export const BootstrapModal: React.FC<BootstrapModalProps> = ({
  isOpen, keys, groups, initialTarget, initialKeyId, host, onAssignKey, onConnectHost, onClose, onKeysChanged, onSaveAndConnect,
}) => {
  const [hostname, setHostname] = useState(initialTarget?.hostname ?? '');
  const [port, setPort] = useState(initialTarget?.port ?? 22);
  const [username, setUsername] = useState(initialTarget?.username ?? 'root');
  const [password, setPassword] = useState('');
  const [showPassword, setShowPassword] = useState(false);
  // Есть только логин и пароль — первым делом создаём для сервера новый ключ.
  const [keyId, setKeyId] = useState(NEW_KEY);
  const [createdKeyName, setCreatedKeyName] = useState('');
  const [installedKeyName, setInstalledKeyName] = useState('');
  const [assignError, setAssignError] = useState<string | null>(null);
  const [hostKeyReplaced, setHostKeyReplaced] = useState(false);
  const [retryPassword, setRetryPassword] = useState('');
  const [showRetryPassword, setShowRetryPassword] = useState(false);

  const [phase, setPhase] = useState<'form' | 'running' | 'success'>('form');
  const [currentStep, setCurrentStep] = useState<BootstrapStep | null>(null);
  const [statusMessage, setStatusMessage] = useState('');
  const [pendingHostKey, setPendingHostKey] = useState<HostKeyInfo | null>(null);
  const [error, setError] = useState<string | null>(null);

  const [serverName, setServerName] = useState('');
  const defaultGroup = groups.find((g) => g.name === 'dev')?.name ?? groups[0]?.name ?? 'dev';
  const [envTag, setEnvTag] = useState<EnvTag>(defaultGroup);

  // Сбрасываем форму только при открытии окна (а не при каждом обновлении
  // списка ключей), чтобы не потерять введённые данные.
  useEffect(() => {
    if (!isOpen) return;
    const target = host ? { hostname: host.hostname, port: host.port, username: host.username } : initialTarget;
    setHostname(target?.hostname ?? '');
    setPort(target?.port ?? 22);
    setUsername(target?.username ?? 'root');
    setServerName(target?.hostname ?? '');
    setKeyId(initialKeyId && keys.some((k) => k.id === initialKeyId) ? initialKeyId : NEW_KEY);
    setCreatedKeyName('');
    setInstalledKeyName('');
    setAssignError(null);
    setHostKeyReplaced(false);
    setRetryPassword('');
    setPassword('');
    setPhase('form');
    setCurrentStep(null);
    setPendingHostKey(null);
    setError(null);
    setEnvTag(groups.find((g) => g.name === 'dev')?.name ?? groups[0]?.name ?? 'dev');
    // host — по id: после привязки ключа список серверов обновляется, и
    // новый объект того же сервера не должен сбрасывать окно с результатом.
  }, [isOpen, initialTarget, initialKeyId, host?.id]);

  useEffect(() => {
    if (!isOpen) return;
    const offProgress = EventsOn('bootstrap:progress', (payload: { step: BootstrapStep; message: string }) => {
      setCurrentStep(payload.step);
      setStatusMessage(payload.message);
    });
    const offHostKey = EventsOn('bootstrap:confirm_host_key', (info: HostKeyInfo) => {
      setPendingHostKey(info);
    });
    return () => { offProgress(); offHostKey(); };
  }, [isOpen]);

  if (!isOpen) return null;

  const handleStart = (e: React.FormEvent) => {
    e.preventDefault();
    if (!hostname.trim() || !password || !keyId) return;
    runBootstrap(password);
  };

  // Повтор с новым паролем прямо из блока ошибки: сервер, пользователь и
  // выбранный ключ остаются прежними.
  const handleRetryPassword = (e: React.FormEvent) => {
    e.preventDefault();
    if (!retryPassword) return;
    const pw = retryPassword;
    setRetryPassword('');
    runBootstrap(pw);
  };

  const runBootstrap = async (pw: string) => {
    const newKey = keyId === NEW_KEY;
    setError(null);
    setPhase('running');
    setCurrentStep(newKey ? 'generate_key' : 'connect_password');
    setStatusMessage(newKey ? 'Создание нового SSH-ключа...' : 'Инициализация подключения...');
    try {
      const res = await RunBootstrap({
        hostname: hostname.trim(),
        port: Number(port) || 22,
        username: username.trim() || 'root',
        password: pw,
        key_id: newKey ? '' : keyId,
        new_key: newKey,
      });
      setPassword('');
      setInstalledKeyName(res.key_name);
      setHostKeyReplaced(res.host_key_replaced);
      if (newKey) {
        setKeyId(res.key_id);
        setCreatedKeyName(res.key_name);
        onKeysChanged();
      }
      if (host && onAssignKey) {
        try {
          await onAssignKey(host.id, res.key_id);
        } catch (err: unknown) {
          setAssignError(err instanceof Error ? err.message : String(err));
        }
      }
      setCurrentStep('done');
      setPhase('success');
      if (!serverName) setServerName(hostname.trim());
    } catch (err: unknown) {
      setPassword('');
      setPendingHostKey(null);
      setError(err instanceof Error ? err.message : String(err));
    }
  };

  const handleHostKeyDecision = (approved: boolean) => {
    setPendingHostKey(null);
    ResolveHostKey(approved);
  };

  const handleClose = () => {
    if (pendingHostKey) ResolveHostKey(false);
    if (phase === 'running') CancelBootstrap();
    setPassword('');
    setRetryPassword('');
    onClose();
  };

  // Шаг создания ключа показываем, только если ключ создаётся (или уже создан).
  const steps = keyId === NEW_KEY || createdKeyName ? STEPS : STEPS.filter((s) => s.id !== 'generate_key');
  // Фокус по пропсам: состояние формы в первом кадре ещё от прошлого открытия.
  const hasTarget = Boolean(host || initialTarget);
  const currentStepIdx = currentStep ? steps.findIndex((s) => s.id === currentStep) : -1;

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/40 p-4 backdrop-blur-sm">
      <div className="w-full max-w-[480px] overflow-hidden rounded-2xl border border-black/10 bg-white/95 shadow-2xl backdrop-blur-xl dark:border-white/10 dark:bg-neutral-900/95">
        <div className="flex items-center justify-between border-b border-black/10 px-5 py-3.5 dark:border-white/10">
          <div>
            <h2 className="text-sm font-semibold text-neutral-900 dark:text-neutral-100">One-Click Bootstrap</h2>
            <p className="text-xs text-neutral-500">{host ? `Перевод сервера «${host.name}» на вход по SSH-ключу` : 'Настройка входа по SSH-ключу на сервере'}</p>
          </div>
          <button type="button" onClick={handleClose} className="rounded-lg p-1.5 text-neutral-400 hover:bg-black/5 dark:hover:bg-white/10">
            <X className="h-4 w-4" />
          </button>
        </div>

        <div className="p-5">
          {phase === 'form' && (
            <form onSubmit={handleStart} className="space-y-3.5">
              <div className="grid grid-cols-12 gap-2.5">
                <div className="col-span-8">
                  <label className="mb-1 block text-xs font-medium text-neutral-600 dark:text-neutral-400">Хост / IP</label>
                  <input type="text" required autoFocus={!hasTarget} readOnly={Boolean(host)} value={hostname} onChange={(e) => setHostname(e.target.value)} placeholder="185.12.34.56" className="w-full read-only:opacity-60 rounded-lg border border-black/10 bg-black/[0.03] px-3 py-1.5 font-mono text-sm outline-none focus:border-blue-500 dark:border-white/10 dark:bg-white/5 dark:text-white" />
                </div>
                <div className="col-span-4">
                  <label className="mb-1 block text-xs font-medium text-neutral-600 dark:text-neutral-400">Порт</label>
                  <input type="number" min={1} max={65535} readOnly={Boolean(host)} value={port} onChange={(e) => setPort(Number(e.target.value))} className="w-full read-only:opacity-60 rounded-lg border border-black/10 bg-black/[0.03] px-3 py-1.5 font-mono text-sm outline-none focus:border-blue-500 dark:border-white/10 dark:bg-white/5 dark:text-white" />
                </div>
              </div>
              <div>
                <label className="mb-1 block text-xs font-medium text-neutral-600 dark:text-neutral-400">Пользователь</label>
                <input type="text" required readOnly={Boolean(host)} value={username} onChange={(e) => setUsername(e.target.value)} className="w-full read-only:opacity-60 rounded-lg border border-black/10 bg-black/[0.03] px-3 py-1.5 font-mono text-sm outline-none focus:border-blue-500 dark:border-white/10 dark:bg-white/5 dark:text-white" />
              </div>
              <div>
                <label className="mb-1 block text-xs font-medium text-neutral-600 dark:text-neutral-400">Временный пароль</label>
                <div className="relative">
                  <input type={showPassword ? 'text' : 'password'} required autoFocus={hasTarget} value={password} onChange={(e) => setPassword(e.target.value)} placeholder="Пароль от VPS" className="w-full rounded-lg border border-black/10 bg-black/[0.03] py-1.5 pl-3 pr-9 text-sm outline-none focus:border-blue-500 dark:border-white/10 dark:bg-white/5 dark:text-white" />
                  <button type="button" onClick={() => setShowPassword((v) => !v)} className="absolute right-2.5 top-1/2 -translate-y-1/2 text-neutral-400">
                    {showPassword ? <EyeOff className="h-4 w-4" /> : <Eye className="h-4 w-4" />}
                  </button>
                </div>
                <p className="mt-1 text-[11px] text-neutral-500">Не сохраняется на диск и стирается из памяти сразу после установки ключа.</p>
              </div>
              <div>
                <label className="mb-1 block text-xs font-medium text-neutral-600 dark:text-neutral-400">SSH-ключ для установки</label>
                <div className="relative flex items-center">
                  <KeyRound className="pointer-events-none absolute left-3 h-3.5 w-3.5 text-amber-500" />
                  <select value={keyId} onChange={(e) => setKeyId(e.target.value)} className="w-full rounded-lg border border-black/10 bg-black/[0.03] py-1.5 pl-8 pr-3 text-sm outline-none focus:border-blue-500 dark:border-white/10 dark:bg-neutral-800 dark:text-white">
                    <option value={NEW_KEY}>Создать новый ключ (ed25519)</option>
                    {keys.map((k) => <option key={k.id} value={k.id}>{k.name} ({k.key_type})</option>)}
                  </select>
                </div>
                {keyId === NEW_KEY && (
                  <p className="mt-1 text-[11px] text-neutral-500">
                    Отдельный ключ для этого сервера. Сохранится в Key Vault только после успешной проверки входа по нему.
                  </p>
                )}
              </div>
              <div className="flex justify-end gap-2 pt-2">
                <button type="button" onClick={handleClose} className="rounded-lg px-3.5 py-1.5 text-xs font-medium text-neutral-600 hover:bg-black/5 dark:text-neutral-300 dark:hover:bg-white/10">Отмена</button>
                <button type="submit" disabled={!keyId} className="rounded-lg bg-blue-600 px-4 py-1.5 text-xs font-medium text-white hover:bg-blue-500 disabled:opacity-50">Настроить и проверить</button>
              </div>
            </form>
          )}

          {phase !== 'form' && (
            <div className="space-y-4">
              <div className="rounded-lg bg-black/5 px-3 py-2 font-mono text-xs text-neutral-700 dark:bg-white/5 dark:text-neutral-300">
                {username}@{hostname}:{port}
              </div>
              <ol className="space-y-2.5">
                {steps.map((step, idx) => {
                  const isDone = phase === 'success' || (currentStepIdx > idx && !error);
                  const isActive = phase === 'running' && currentStepIdx === idx && !error;
                  const isFailed = Boolean(error) && currentStepIdx === idx;
                  return (
                    <li key={step.id} className="space-y-2">
                      <div className="flex items-center gap-2.5 text-sm">
                        {isDone ? <CheckCircle2 className="h-4 w-4 shrink-0 text-emerald-500" /> : isFailed ? <AlertTriangle className="h-4 w-4 shrink-0 text-red-500" /> : isActive ? <Loader2 className="h-4 w-4 shrink-0 animate-spin text-blue-500" /> : <span className="h-4 w-4 shrink-0 rounded-full border border-neutral-300 dark:border-neutral-700" />}
                        <span className={isDone || isActive ? 'text-neutral-900 dark:text-neutral-100' : 'text-neutral-400'}>{step.label}</span>
                      </div>
                      {step.id === 'connect_password' && pendingHostKey?.changed && (
                        <div className="ml-6 rounded-xl border border-red-500/40 bg-red-500/10 p-3">
                          <div className="flex items-center gap-2 text-xs font-semibold text-red-700 dark:text-red-300">
                            <ShieldAlert className="h-4 w-4" /> Ключ сервера изменился
                          </div>
                          <p className="mt-1.5 text-[11px] leading-relaxed text-neutral-700 dark:text-neutral-300">
                            Сервер предъявил не тот ключ, что записан в known_hosts. Так бывает после переустановки сервера, но так же выглядит и перехват соединения. Пароль пока не отправлен.
                          </p>
                          <div className="mt-2 space-y-1.5 font-mono text-[11px] text-neutral-700 dark:text-neutral-300">
                            <div>
                              <div className="mb-0.5 font-sans text-neutral-500">Был:</div>
                              {(pendingHostKey.recorded_fingerprints ?? []).map((fp) => (
                                <div key={fp} className="break-all rounded bg-black/10 p-1.5 line-through opacity-70 dark:bg-black/30">{fp}</div>
                              ))}
                            </div>
                            <div>
                              <div className="mb-0.5 font-sans text-neutral-500">Сейчас ({pendingHostKey.key_type}):</div>
                              <div className="break-all rounded bg-black/10 p-1.5 dark:bg-black/30">{pendingHostKey.fingerprint}</div>
                            </div>
                          </div>
                          <p className="mt-2 text-[11px] leading-relaxed text-neutral-600 dark:text-neutral-400">
                            Сверьте новый отпечаток в веб-консоли хостера: <span className="select-all font-mono">ssh-keygen -lf {hostKeyFile(pendingHostKey.key_type)}</span>
                          </p>
                          <div className="mt-3 flex justify-end gap-2">
                            <button type="button" onClick={() => handleHostKeyDecision(false)} className="rounded-md px-2.5 py-1 text-xs font-medium text-neutral-600 hover:bg-black/10 dark:text-neutral-300">Отмена</button>
                            <button type="button" onClick={() => handleHostKeyDecision(true)} className="rounded-md bg-red-600 px-3 py-1 text-xs font-medium text-white hover:bg-red-500">Сервер переустановлен — заменить ключ</button>
                          </div>
                        </div>
                      )}
                      {step.id === 'connect_password' && pendingHostKey && !pendingHostKey.changed && (
                        <div className="ml-6 rounded-xl border border-amber-500/30 bg-amber-500/10 p-3">
                          <div className="flex items-center gap-2 text-xs font-semibold text-amber-800 dark:text-amber-300">
                            <ShieldAlert className="h-4 w-4" /> Подтвердите отпечаток нового хоста
                          </div>
                          <div className="mt-2 space-y-1 font-mono text-[11px] text-neutral-700 dark:text-neutral-300">
                            <div>Тип: {pendingHostKey.key_type}</div>
                            <div className="break-all rounded bg-black/10 p-1.5 dark:bg-black/30">{pendingHostKey.fingerprint}</div>
                          </div>
                          <div className="mt-3 flex justify-end gap-2">
                            <button type="button" onClick={() => handleHostKeyDecision(false)} className="rounded-md px-2.5 py-1 text-xs font-medium text-neutral-600 hover:bg-black/10 dark:text-neutral-300">Отмена</button>
                            <button type="button" onClick={() => handleHostKeyDecision(true)} className="rounded-md bg-amber-600 px-3 py-1 text-xs font-medium text-white hover:bg-amber-500">Доверять этому хосту</button>
                          </div>
                        </div>
                      )}
                    </li>
                  );
                })}
              </ol>

              {phase === 'running' && !error && statusMessage && <p className="text-xs text-neutral-500">{statusMessage}</p>}

              {error && (
                <div className="rounded-xl border border-red-500/30 bg-red-500/10 p-3 text-xs text-red-700 dark:text-red-300">
                  <div className="font-semibold">Ошибка настройки</div>
                  <BootstrapError text={error} />
                  {isPasswordDisabled(error) && (
                    <OtherComputerAccess
                      keys={keys}
                      keyId={keyId}
                      login={`${username.trim() || 'root'}@${hostname.trim()}`}
                      hostName={host?.name}
                      onKeyCreated={(k) => { setKeyId(k.id); onKeysChanged(); }}
                      onFinish={async (id) => {
                        if (host) {
                          await onAssignKey?.(host.id, id);
                          onConnectHost?.(host.id);
                          onClose();
                          return;
                        }
                        onSaveAndConnect({
                          name: serverName.trim() || hostname.trim(), hostname: hostname.trim(), port: Number(port) || 22,
                          username: username.trim() || 'root', key_id: id, env_tag: envTag,
                        });
                      }}
                    />
                  )}
                  {isPasswordRejected(error) ? (
                    <form onSubmit={handleRetryPassword} className="mt-3 space-y-1.5 border-t border-red-500/20 pt-2.5">
                      <label htmlFor="bootstrap-retry-password" className="block font-medium text-neutral-700 dark:text-neutral-300">
                        Новый пароль для «{username.trim() || 'root'}»
                      </label>
                      <div className="flex gap-2">
                        <div className="relative flex-1">
                          <input id="bootstrap-retry-password" type={showRetryPassword ? 'text' : 'password'} autoFocus value={retryPassword} onChange={(e) => setRetryPassword(e.target.value)} placeholder="Пароль из панели хостера" className="w-full rounded-lg border border-black/10 bg-white/80 py-1.5 pl-3 pr-9 text-sm text-neutral-900 outline-none focus:border-blue-500 dark:border-white/10 dark:bg-white/5 dark:text-white" />
                          <button type="button" onClick={() => setShowRetryPassword((v) => !v)} aria-label={showRetryPassword ? 'Скрыть пароль' : 'Показать пароль'} className="absolute right-2.5 top-1/2 -translate-y-1/2 text-neutral-400">
                            {showRetryPassword ? <EyeOff className="h-4 w-4" /> : <Eye className="h-4 w-4" />}
                          </button>
                        </div>
                        <button type="submit" disabled={!retryPassword} className="rounded-md bg-red-600 px-3 py-1 text-xs font-medium text-white hover:bg-red-500 disabled:opacity-50">Повторить</button>
                      </div>
                      <button type="button" onClick={() => { setError(null); setPhase('form'); }} className="text-[11px] text-neutral-500 hover:underline">Изменить сервер, пользователя или ключ</button>
                    </form>
                  ) : (
                    <div className="mt-2.5 flex justify-end">
                      <button type="button" onClick={() => { setError(null); setPhase('form'); }} className="rounded-md bg-red-600 px-3 py-1 text-xs font-medium text-white hover:bg-red-500">Попробовать снова</button>
                    </div>
                  )}
                </div>
              )}

              {phase === 'success' && hostKeyReplaced && (
                <p className="flex items-center gap-1.5 text-xs text-neutral-600 dark:text-neutral-400">
                  <ShieldAlert className="h-3.5 w-3.5 shrink-0 text-amber-500" />
                  Ключ хоста заменён в ~/.ssh/known_hosts, старая запись удалена.
                </p>
              )}

              {phase === 'success' && host && (
                <div className="space-y-3 border-t border-black/10 pt-3.5 dark:border-white/10">
                  {assignError ? (
                    <div className="rounded-xl border border-red-500/30 bg-red-500/10 p-3 text-xs text-red-700 dark:text-red-300">
                      Ключ «{installedKeyName}» установлен, но не привязан к серверу: {assignError}. Выберите его через «Изменить сервер».
                    </div>
                  ) : (
                    <p className="flex items-center gap-1.5 text-xs text-neutral-600 dark:text-neutral-400">
                      <KeyRound className="h-3.5 w-3.5 shrink-0 text-amber-500" />
                      Сервер «{host.name}» теперь входит по ключу «{installedKeyName}»{createdKeyName ? ' — новый ключ сохранён в Key Vault' : ''}.
                    </p>
                  )}
                  <button type="button" onClick={() => { onConnectHost?.(host.id); onClose(); }} className="flex w-full items-center justify-center gap-2 rounded-lg bg-emerald-600 py-2 text-xs font-semibold text-white hover:bg-emerald-500">
                    <Terminal className="h-4 w-4" /> Открыть в терминале
                  </button>
                </div>
              )}

              {phase === 'success' && !host && (
                <div className="space-y-3 border-t border-black/10 pt-3.5 dark:border-white/10">
                  {createdKeyName && (
                    <p className="flex items-center gap-1.5 text-xs text-neutral-600 dark:text-neutral-400">
                      <KeyRound className="h-3.5 w-3.5 shrink-0 text-amber-500" />
                      Новый ключ «{createdKeyName}» сохранён в Key Vault.
                    </p>
                  )}
                  <div>
                    <label className="mb-1 block text-xs font-medium text-neutral-600 dark:text-neutral-400">Имя сервера</label>
                    <input type="text" value={serverName} onChange={(e) => setServerName(e.target.value)} className="w-full rounded-lg border border-black/10 bg-black/[0.03] px-3 py-1.5 text-sm outline-none focus:border-blue-500 dark:border-white/10 dark:bg-white/5 dark:text-white" />
                  </div>
                  <div className="flex flex-wrap gap-1.5">
                    {groups.map((opt) => (
                      <button key={opt.name} type="button" onClick={() => setEnvTag(opt.name)} className={`flex items-center justify-center gap-1.5 rounded-lg border px-2.5 py-1.5 text-xs font-medium ${envTag === opt.name ? 'border-blue-500 bg-blue-500/10 text-blue-700 dark:text-blue-300' : 'border-black/10 dark:border-white/10'}`}>
                        <span className="h-2 w-2 rounded-full" style={{ backgroundColor: opt.color }} /> {opt.name}
                      </button>
                    ))}
                  </div>
                  <button type="button" onClick={() => onSaveAndConnect({ name: serverName.trim() || hostname.trim(), hostname: hostname.trim(), port: Number(port) || 22, username: username.trim() || 'root', key_id: keyId, env_tag: envTag })} className="flex w-full items-center justify-center gap-2 rounded-lg bg-emerald-600 py-2 text-xs font-semibold text-white hover:bg-emerald-500">
                    <Terminal className="h-4 w-4" /> Сохранить и открыть в терминале
                  </button>
                </div>
              )}
            </div>
          )}
        </div>
      </div>
    </div>
  );
};
