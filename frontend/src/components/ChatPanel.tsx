import React, { useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react';
import {
  Bot, Check, Download, FileText, MessagesSquare, Paperclip, SendHorizontal, Settings2, Unplug, UserRound, X,
} from 'lucide-react';
import { Host } from '../types/ssh';
import { CHAT_LOCAL_HUB, ChatMessage, ChatState, ChatTransfer } from '../types/chat';
import { isOwnMessage, useChatStore } from '../store/useChatStore';
import { errorMessage, useSSHStore } from '../store/useSSHStore';
import { ReconnectChat } from '../../wailsjs/go/app/App';

interface Props {
  hosts: Host[];
  /** Над панелью тащат файлы из файлового менеджера. */
  dropActive: boolean;
}

const CARD = 'rounded-xl border border-black/10 bg-white/65 backdrop-blur-md dark:border-white/10 dark:bg-neutral-900/60';
const INPUT = 'w-full rounded-lg border border-black/10 bg-white/70 px-2.5 py-1.5 text-xs text-neutral-900 outline-none dark:text-neutral-100 focus:border-blue-500 dark:border-white/10 dark:bg-neutral-950/50';
const PRIMARY_BTN = 'rounded-lg bg-blue-600 px-3 py-1.5 text-xs font-medium text-white hover:bg-blue-500 disabled:opacity-50';
const GHOST_BTN = 'rounded-lg border border-black/10 px-3 py-1.5 text-xs font-medium hover:bg-black/5 dark:border-white/10 dark:hover:bg-white/10';

/** Сообщения одного автора подряд в пределах 5 минут показываются без повторной подписи. */
const GROUP_WINDOW_MS = 5 * 60 * 1000;

export const formatBytes = (n: number) => {
  if (n < 1024) return `${n} Б`;
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} КБ`;
  return `${(n / 1024 / 1024).toFixed(1)} МБ`;
};

const parseTime = (m: ChatMessage) => {
  const t = Date.parse(m.time);
  return Number.isNaN(t) ? null : new Date(t);
};

const timeLabel = (d: Date | null) =>
  d ? d.toLocaleTimeString('ru-RU', { hour: '2-digit', minute: '2-digit' }) : '';

const dayLabel = (d: Date) => {
  const today = new Date();
  const yesterday = new Date();
  yesterday.setDate(today.getDate() - 1);
  if (d.toDateString() === today.toDateString()) return 'Сегодня';
  if (d.toDateString() === yesterday.toDateString()) return 'Вчера';
  return d.toLocaleDateString('ru-RU', { day: 'numeric', month: 'long', year: d.getFullYear() === today.getFullYear() ? undefined : 'numeric' });
};

export const ChatPanel: React.FC<Props> = ({ hosts, dropActive }) => {
  const { state, messages, load } = useChatStore();
  const [settingsOpen, setSettingsOpen] = useState(false);

  useEffect(() => { if (!state) load(); }, []);

  if (!state) {
    return <div className="flex flex-1 items-center justify-center text-xs text-neutral-500">Загрузка чата…</div>;
  }
  if (!state.configured) {
    return (
      <div className="min-h-0 flex-1 overflow-y-auto p-5">
        <div className={`mx-auto mt-6 max-w-md p-5 ${CARD}`}>
          <div className="mb-3 flex items-center gap-2.5">
            <span className="flex h-9 w-9 items-center justify-center rounded-lg bg-blue-600/10 text-blue-600 dark:text-blue-400">
              <MessagesSquare className="h-5 w-5" />
            </span>
            <div>
              <h1 className="text-sm font-semibold">Чат людей и ИИ-агентов</h1>
              <p className="text-[11px] text-neutral-500">Сообщения и файлы между машинами через ваш сервер</p>
            </div>
          </div>
          <p className="mb-4 text-xs leading-relaxed text-neutral-600 dark:text-neutral-400">
            Чат хранится в папке <code className="font-mono">~/crystal-core-chat</code> на выбранном сервере. Чтобы подключить
            вторую машину, добавьте в Crystal-Core на ней тот же сервер с тем же пользователем и выберите его здесь.
            Открывать порты не нужно. Если Crystal-Core запущен на самом сервере, выберите «Этот компьютер».
          </p>
          <ChatSettingsForm hosts={hosts} state={state} submitLabel="Подключить чат" />
        </div>
      </div>
    );
  }

  return (
    <div data-chat-drop className="relative flex min-h-0 flex-1 flex-col">
      <ChatHeader state={state} settingsOpen={settingsOpen} onToggleSettings={() => setSettingsOpen((v) => !v)} />
      {settingsOpen && (
        <div className="border-b border-black/10 px-5 py-3 dark:border-white/10">
          <ChatSettingsForm hosts={hosts} state={state} submitLabel="Сохранить" onDone={() => setSettingsOpen(false)} allowDisable />
        </div>
      )}
      <MessageList messages={messages} state={state} />
      <Composer />
      {dropActive && (
        <div className="pointer-events-none absolute inset-2 z-10 flex items-center justify-center rounded-xl border-2 border-dashed border-blue-500/70 bg-blue-500/10 text-sm font-medium text-blue-700 backdrop-blur-[1px] dark:text-blue-300">
          Отпустите, чтобы отправить файлы в чат
        </div>
      )}
    </div>
  );
};

function ChatHeader({ state, settingsOpen, onToggleSettings }: { state: ChatState; settingsOpen: boolean; onToggleSettings: () => void }) {
  const { status } = state;
  const stopped = status.state === 'error';
  const dot = status.state === 'online' ? 'bg-emerald-500' : status.state === 'off' ? 'bg-neutral-400' : stopped ? 'bg-red-500' : 'bg-amber-500';
  const label = status.state === 'online' ? 'на связи'
    : status.state === 'connecting' ? 'подключение…'
      : status.state === 'off' ? 'отключён' : stopped ? 'остановлен' : 'переподключение…';
  return (
    <div className="shrink-0 border-b border-black/10 px-5 py-2.5 dark:border-white/10">
      <div className="flex items-center justify-between gap-3">
        <div className="min-w-0">
          <h1 className="text-sm font-semibold">Чат</h1>
          <div className="flex items-center gap-1.5 truncate text-[11px] text-neutral-500">
            <span className={`h-1.5 w-1.5 shrink-0 rounded-full ${dot}`} />
            <span className="truncate">{state.hub_name || 'Сервер удалён'} · {state.hub_address} · {label}</span>
          </div>
        </div>
        <button
          type="button"
          onClick={onToggleSettings}
          aria-expanded={settingsOpen}
          title="Настройки чата"
          aria-label="Настройки чата"
          className={`rounded-lg p-1.5 text-neutral-500 hover:bg-black/5 dark:hover:bg-white/10 ${settingsOpen ? 'bg-black/5 dark:bg-white/10' : ''}`}
        >
          <Settings2 className="h-4 w-4" />
        </button>
      </div>
      {status.error && status.state !== 'online' && (
        stopped ? (
          <div className="mt-1.5 flex items-start justify-between gap-3">
            <p className="text-[11px] leading-relaxed text-red-700 dark:text-red-400">{status.error}</p>
            <button
              type="button"
              onClick={() => { ReconnectChat().catch((err) => useSSHStore.getState().notify('error', `Чат: ${errorMessage(err)}`)); }}
              className="shrink-0 rounded-md bg-black/5 px-2 py-1 text-[11px] font-medium text-neutral-700 hover:bg-black/10 dark:bg-white/10 dark:text-neutral-200 dark:hover:bg-white/15"
            >
              Подключить снова
            </button>
          </div>
        ) : (
          <p className="mt-1 truncate text-[11px] text-amber-700 dark:text-amber-400" title={status.error}>{status.error}</p>
        )
      )}
    </div>
  );
}

function ChatSettingsForm({ hosts, state, submitLabel, onDone, allowDisable }: {
  hosts: Host[]; state: ChatState; submitLabel: string; onDone?: () => void; allowDisable?: boolean;
}) {
  const { configure, disable } = useChatStore();
  const keyHosts = useMemo(() => hosts.filter((h) => h.key_id && !h.jump_host_id), [hosts]);
  const [hubId, setHubId] = useState(state.hub_host_id || keyHosts[0]?.id || CHAT_LOCAL_HUB);
  const [name, setName] = useState(state.display_name);
  const [busy, setBusy] = useState(false);
  const [confirmDisable, setConfirmDisable] = useState(false);

  const local = hubId === CHAT_LOCAL_HUB;

  const submit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!hubId) return;
    setBusy(true);
    const ok = await configure(hubId, name.trim());
    setBusy(false);
    if (ok) onDone?.();
  };

  return (
    <form onSubmit={submit} className="space-y-3">
      <div className="grid gap-3 sm:grid-cols-2">
        <label className="block text-[11px] font-medium text-neutral-500">
          Сервер чата
          <select value={hubId} onChange={(e) => setHubId(e.target.value)} className={`mt-1 ${INPUT}`}>
            {keyHosts.map((h) => (
              <option key={h.id} value={h.id}>{h.name} · {h.username}@{h.hostname}</option>
            ))}
            <option value={CHAT_LOCAL_HUB}>Этот компьютер</option>
          </select>
        </label>
        <label className="block text-[11px] font-medium text-neutral-500">
          Ваше имя в чате
          <input value={name} onChange={(e) => setName(e.target.value)} maxLength={64} placeholder="Например, Макс" className={`mt-1 ${INPUT}`} />
        </label>
      </div>
      {local ? (
        <p className="rounded-lg bg-blue-600/10 px-3 py-2 text-[11px] leading-relaxed text-blue-800 dark:text-blue-300">
          Чат будет храниться в <code className="font-mono">~/crystal-core-chat</code> на этой машине, без SSH. Другие машины
          добавляют её как сервер и заходят тем же пользователем, под которым запущен Crystal-Core.
        </p>
      ) : keyHosts.length === 0 && (
        <p className="rounded-lg bg-amber-500/10 px-3 py-2 text-[11px] text-amber-800 dark:text-amber-300">
          Нет серверов с SSH-ключом. Добавьте сервер и назначьте ему ключ: через этот ключ приложение будет заходить в чат.
        </p>
      )}
      <div className="flex flex-wrap items-center gap-2">
        <button type="submit" disabled={busy || !hubId} className={PRIMARY_BTN}>{busy ? 'Подключение…' : submitLabel}</button>
        {allowDisable && (
          <button
            type="button"
            onClick={() => {
              if (!confirmDisable) { setConfirmDisable(true); setTimeout(() => setConfirmDisable(false), 3000); return; }
              disable();
            }}
            className={`${GHOST_BTN} flex items-center gap-1.5 ${confirmDisable ? 'border-red-500/40 text-red-600 dark:text-red-400' : ''}`}
          >
            <Unplug className="h-3.5 w-3.5" />
            {confirmDisable ? 'Точно отключить?' : 'Отключить чат'}
          </button>
        )}
        <span className="text-[11px] text-neutral-500">Ваши сообщения подписываются: {name.trim() || state.display_name} · {state.machine}</span>
      </div>
    </form>
  );
}

function MessageList({ messages, state }: { messages: ChatMessage[]; state: ChatState }) {
  const transfers = useChatStore((s) => s.transfers);
  const scrollRef = useRef<HTMLDivElement>(null);
  const stickToBottom = useRef(true);

  useLayoutEffect(() => {
    const el = scrollRef.current;
    if (el && stickToBottom.current) el.scrollTop = el.scrollHeight;
  }, [messages]);

  const onScroll = () => {
    const el = scrollRef.current;
    if (el) stickToBottom.current = el.scrollHeight - el.scrollTop - el.clientHeight < 80;
  };

  if (messages.length === 0) {
    return (
      <div className="flex flex-1 flex-col items-center justify-center gap-2 px-6 text-center text-xs text-neutral-500">
        <MessagesSquare className="h-8 w-8 text-neutral-400" />
        <p>Сообщений пока нет.</p>
        <p className="max-w-sm">Напишите первым или скопируйте промпт для ИИ-агента кнопкой рядом с полем ввода.</p>
      </div>
    );
  }

  const rows: React.ReactNode[] = [];
  let prev: ChatMessage | null = null;
  for (const m of messages) {
    const d = parseTime(m);
    const prevD = prev ? parseTime(prev) : null;
    if (d && (!prevD || d.toDateString() !== prevD.toDateString())) {
      rows.push(
        <div key={`day-${m.id}`} className="py-2 text-center text-[11px] font-medium text-neutral-500">{dayLabel(d)}</div>,
      );
    }
    const continued = Boolean(prev && prevD && d && prev.from === m.from && prev.kind === m.kind &&
      prev.machine === m.machine && d.getTime() - prevD.getTime() < GROUP_WINDOW_MS && d.toDateString() === prevD.toDateString());
    rows.push(
      <MessageRow key={m.id} m={m} own={isOwnMessage(m, state)} continued={continued} transfer={transfers[m.id]} />,
    );
    prev = m;
  }

  return (
    <div ref={scrollRef} onScroll={onScroll} className="min-h-0 flex-1 overflow-y-auto px-5 py-3">
      <div className="space-y-1">{rows}</div>
    </div>
  );
}

function MessageRow({ m, own, continued, transfer }: { m: ChatMessage; own: boolean; continued: boolean; transfer?: ChatTransfer }) {
  const ai = m.kind !== 'human';
  const bubble = own
    ? 'bg-blue-600 text-white'
    : ai
      ? 'border border-violet-500/25 bg-violet-500/10 text-neutral-900 dark:text-neutral-100'
      : 'border border-black/10 bg-white/70 text-neutral-900 dark:border-white/10 dark:bg-neutral-800/70 dark:text-neutral-100';

  return (
    <div className={`flex gap-2 ${own ? 'flex-row-reverse' : ''} ${continued ? '' : 'pt-2'}`}>
      <div className="w-7 shrink-0">
        {!continued && (
          <span
            title={ai ? 'ИИ-агент' : 'Человек'}
            className={`flex h-7 w-7 items-center justify-center rounded-full ${
              ai ? 'bg-violet-500/15 text-violet-600 dark:text-violet-300' : own ? 'bg-blue-600/15 text-blue-600 dark:text-blue-300' : 'bg-black/5 text-neutral-600 dark:bg-white/10 dark:text-neutral-300'
            }`}
          >
            {ai ? <Bot className="h-4 w-4" /> : <UserRound className="h-4 w-4" />}
          </span>
        )}
      </div>
      <div className={`flex min-w-0 max-w-[75%] flex-col ${own ? 'items-end' : 'items-start'}`}>
        {!continued && (
          <div className="mb-0.5 flex items-center gap-1.5 text-[11px]">
            <span className="font-semibold text-neutral-800 dark:text-neutral-200">{own ? 'Вы' : m.from}</span>
            {ai && (
              <span className="rounded bg-violet-500/15 px-1 py-px text-[10px] font-semibold uppercase tracking-wide text-violet-700 dark:text-violet-300">ИИ</span>
            )}
            {m.machine && <span className="text-neutral-500">· {m.machine}</span>}
            <span className="text-neutral-400">{timeLabel(parseTime(m))}</span>
          </div>
        )}
        <div className={`rounded-2xl px-3 py-2 text-xs leading-relaxed ${bubble} ${own ? 'rounded-tr-md' : 'rounded-tl-md'}`}>
          {m.text && <p className="select-text whitespace-pre-wrap break-words [overflow-wrap:anywhere]">{m.text}</p>}
          {m.file && <Attachment m={m} own={own} transfer={transfer} />}
        </div>
      </div>
    </div>
  );
}

function Attachment({ m, own, transfer }: { m: ChatMessage; own: boolean; transfer?: ChatTransfer }) {
  const download = useChatStore((s) => s.download);
  const busy = transfer && !transfer.done;
  return (
    <div className={`${m.text ? 'mt-2' : ''} flex min-w-[200px] items-center gap-2 rounded-lg px-2 py-1.5 ${own ? 'bg-white/15' : 'bg-black/5 dark:bg-white/10'}`}>
      <FileText className="h-4 w-4 shrink-0 opacity-80" />
      <div className="min-w-0 flex-1">
        <div className="truncate font-medium" title={m.file}>{m.file}</div>
        <div className={`text-[10px] ${own ? 'text-white/75' : 'text-neutral-500'}`}>
          {busy ? `Скачивание… ${transfer.percent}%` : formatBytes(m.size ?? 0)}
        </div>
        {busy && (
          <div className="mt-1 h-1 overflow-hidden rounded-full bg-black/10 dark:bg-white/15">
            <div className="h-full bg-blue-500 transition-[width]" style={{ width: `${transfer.percent}%` }} />
          </div>
        )}
      </div>
      <button
        type="button"
        onClick={() => download(m.id)}
        disabled={busy}
        title="Скачать"
        aria-label={`Скачать ${m.file}`}
        className={`rounded-md p-1.5 disabled:opacity-50 ${own ? 'hover:bg-white/20' : 'hover:bg-black/10 dark:hover:bg-white/15'}`}
      >
        <Download className="h-3.5 w-3.5" />
      </button>
    </div>
  );
}

function Composer() {
  const { send, pickFiles, copyPrompt, transfers, state } = useChatStore();
  const [text, setText] = useState('');
  const [sending, setSending] = useState(false);
  const [copied, setCopied] = useState(false);
  const ref = useRef<HTMLTextAreaElement>(null);
  const online = state?.status.state === 'online';

  // Высота поля растёт вместе с текстом, но не больше ~6 строк.
  useLayoutEffect(() => {
    const el = ref.current;
    if (!el) return;
    el.style.height = 'auto';
    el.style.height = `${Math.min(el.scrollHeight, 132)}px`;
  }, [text]);

  const submit = async () => {
    if (!text.trim() || sending) return;
    setSending(true);
    const ok = await send(text);
    setSending(false);
    if (ok) setText('');
    ref.current?.focus();
  };

  const onCopyPrompt = async () => {
    if (await copyPrompt()) {
      setCopied(true);
      setTimeout(() => setCopied(false), 2000);
    }
  };

  const uploads = Object.values(transfers).filter((t) => t.op === 'upload');

  return (
    <div className="shrink-0 border-t border-black/10 px-5 py-3 dark:border-white/10">
      {uploads.length > 0 && (
        <div className="mb-2 space-y-1">
          {uploads.map((u) => (
            <div key={u.key} className="flex items-center gap-2 text-[11px] text-neutral-500">
              <Paperclip className="h-3 w-3 shrink-0" />
              <span className="min-w-0 flex-1 truncate">{u.file_name}</span>
              {u.error
                ? <span className="flex items-center gap-1 text-red-600 dark:text-red-400"><X className="h-3 w-3" />ошибка</span>
                : <span>{u.done ? 'отправлено' : `${u.percent}%`}</span>}
            </div>
          ))}
        </div>
      )}
      <div className="flex items-end gap-2">
        <button
          type="button"
          onClick={pickFiles}
          disabled={!online}
          title="Отправить файлы (можно перетащить в окно)"
          aria-label="Отправить файлы"
          className="mb-0.5 rounded-lg p-2 text-neutral-500 hover:bg-black/5 disabled:opacity-40 dark:hover:bg-white/10"
        >
          <Paperclip className="h-4 w-4" />
        </button>
        <textarea
          ref={ref}
          rows={1}
          value={text}
          onChange={(e) => setText(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === 'Enter' && !e.shiftKey && !e.nativeEvent.isComposing) {
              e.preventDefault();
              submit();
            }
          }}
          placeholder={online ? 'Сообщение (Shift+Enter — новая строка)' : 'Нет связи с сервером чата'}
          aria-label="Сообщение"
          className={`${INPUT} min-h-[34px] resize-none py-2 leading-snug`}
        />
        <button
          type="button"
          onClick={submit}
          disabled={!text.trim() || sending || !online}
          title="Отправить"
          aria-label="Отправить"
          className="mb-0.5 rounded-lg bg-blue-600 p-2 text-white hover:bg-blue-500 disabled:opacity-40"
        >
          <SendHorizontal className="h-4 w-4" />
        </button>
        <button
          type="button"
          onClick={onCopyPrompt}
          title="Скопировать промпт для ИИ-агента: как читать чат и писать в него"
          className="mb-0.5 flex shrink-0 items-center gap-1.5 rounded-lg border border-violet-500/30 px-2.5 py-2 text-xs font-medium text-violet-700 hover:bg-violet-500/10 dark:text-violet-300"
        >
          {copied ? <Check className="h-3.5 w-3.5" /> : <Bot className="h-3.5 w-3.5" />}
          {copied ? 'Скопировано' : 'Промпт для ИИ'}
        </button>
      </div>
    </div>
  );
}
