import { create } from 'zustand';
import {
  ConfigureChat, DisableChat, DownloadChatFile, GetChatAgentPrompt, GetChatState, ListChatMessages,
  MarkChatRead, PickAndSendChatFiles, SendChatFiles, SendChatMessage,
} from '../../wailsjs/go/app/App';
import { ChatMessage, ChatState, ChatStatus, ChatTransfer } from '../types/chat';
import { errorMessage, useSSHStore } from './useSSHStore';

const notify = (kind: 'error' | 'info', text: string) => useSSHStore.getState().notify(kind, text);

/** Своё сообщение: отправлено человеком с этой машины под текущим именем. */
export const isOwnMessage = (m: ChatMessage, st: ChatState | null) =>
  Boolean(st) && m.kind === 'human' && m.from === st!.display_name && m.machine === st!.machine;

function mergeMessages(current: ChatMessage[], incoming: ChatMessage[]): ChatMessage[] {
  if (incoming.length === 0) return current;
  const byId = new Map(current.map((m) => [m.id, m]));
  for (const m of incoming) byId.set(m.id, m);
  return [...byId.values()].sort((a, b) => (a.id < b.id ? -1 : a.id > b.id ? 1 : 0)).slice(-1000);
}

interface ChatStore {
  state: ChatState | null;
  messages: ChatMessage[];
  transfers: Record<string, ChatTransfer>;
  /** Раздел чата открыт и окно видно — новые сообщения сразу прочитаны. */
  visible: boolean;

  load: () => Promise<void>;
  configure: (hubHostId: string, displayName: string) => Promise<boolean>;
  disable: () => Promise<void>;
  send: (text: string) => Promise<boolean>;
  sendFiles: (paths: string[]) => Promise<void>;
  pickFiles: () => Promise<void>;
  download: (id: string) => Promise<void>;
  copyPrompt: () => Promise<boolean>;
  setVisible: (visible: boolean) => void;
  markRead: () => void;

  onMessages: (msgs: ChatMessage[]) => void;
  onStatus: (st: ChatStatus) => void;
  onProgress: (p: ChatTransfer) => void;
}

export const useChatStore = create<ChatStore>((set, get) => ({
  state: null,
  messages: [],
  transfers: {},
  visible: false,

  load: async () => {
    try {
      const [st, msgs] = await Promise.all([GetChatState(), ListChatMessages()]);
      set({ state: st as ChatState, messages: mergeMessages([], (msgs ?? []) as ChatMessage[]) });
    } catch (err) {
      notify('error', `Чат: ${errorMessage(err)}`);
    }
  },

  configure: async (hubHostId, displayName) => {
    try {
      const st = await ConfigureChat({ hub_host_id: hubHostId, display_name: displayName });
      const changedHub = get().state?.hub_host_id !== hubHostId;
      set({ state: st as ChatState, ...(changedHub ? { messages: [] } : {}) });
      const msgs = await ListChatMessages();
      set({ messages: mergeMessages(changedHub ? [] : get().messages, (msgs ?? []) as ChatMessage[]) });
      return true;
    } catch (err) {
      notify('error', `Чат: ${errorMessage(err)}`);
      return false;
    }
  },

  disable: async () => {
    try {
      await DisableChat();
      set({ messages: [], transfers: {} });
      await get().load();
    } catch (err) {
      notify('error', `Чат: ${errorMessage(err)}`);
    }
  },

  send: async (text) => {
    try {
      const m = await SendChatMessage(text);
      set({ messages: mergeMessages(get().messages, [m as ChatMessage]) });
      get().markRead();
      return true;
    } catch (err) {
      notify('error', `Сообщение не отправлено: ${errorMessage(err)}`);
      return false;
    }
  },

  sendFiles: async (paths) => {
    if (paths.length === 0) return;
    try {
      await SendChatFiles(paths);
    } catch (err) {
      notify('error', `Файл не отправлен: ${errorMessage(err)}`);
    }
  },

  pickFiles: async () => {
    try {
      await PickAndSendChatFiles();
    } catch (err) {
      notify('error', `Файл не отправлен: ${errorMessage(err)}`);
    }
  },

  download: async (id) => {
    try {
      const path = await DownloadChatFile(id);
      if (path) notify('info', `Сохранено: ${path}`);
    } catch (err) {
      notify('error', `Скачивание: ${errorMessage(err)}`);
    }
  },

  copyPrompt: async () => {
    try {
      const prompt = await GetChatAgentPrompt();
      await navigator.clipboard.writeText(prompt);
      return true;
    } catch (err) {
      notify('error', `Промпт для ИИ: ${errorMessage(err)}`);
      return false;
    }
  },

  setVisible: (visible) => {
    set({ visible });
    if (visible) get().markRead();
  },

  markRead: () => {
    const { messages, state } = get();
    const last = messages[messages.length - 1];
    if (!state || !last || last.id <= state.last_read_id) return;
    set({ state: { ...state, last_read_id: last.id } });
    MarkChatRead(last.id).catch(() => { /* не критично: счётчик пересчитается при следующем чтении */ });
  },

  onMessages: (msgs) => {
    set({ messages: mergeMessages(get().messages, msgs ?? []) });
    if (get().visible && document.visibilityState === 'visible') get().markRead();
  },

  onStatus: (status) => {
    const st = get().state;
    if (st) set({ state: { ...st, status } });
    // После переподключения подтягиваем то, что пришло, пока связи не было.
    if (status.state === 'online' || status.state === 'off') get().load();
  },

  onProgress: (p) => {
    set({ transfers: { ...get().transfers, [p.key]: p } });
    if (p.done) {
      // Ошибки показывает вызвавшее действие (sendFiles/download), здесь только убираем строку.
      setTimeout(() => {
        const { [p.key]: cur, ...rest } = get().transfers;
        if (cur?.done) set({ transfers: rest });
      }, p.error ? 4000 : 1200);
    }
  },
}));

/** Непрочитанные чужие сообщения. */
export const selectUnread = (s: ChatStore) => {
  if (!s.state?.configured) return 0;
  const lastRead = s.state.last_read_id;
  let n = 0;
  for (let i = s.messages.length - 1; i >= 0; i--) {
    const m = s.messages[i];
    if (m.id <= lastRead) break;
    if (!isOwnMessage(m, s.state)) n++;
  }
  return n;
};
