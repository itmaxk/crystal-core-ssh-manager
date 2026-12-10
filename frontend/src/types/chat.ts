export type ChatKind = 'human' | 'ai';

export interface ChatMessage {
  id: string;
  from: string;
  kind: ChatKind | string;
  machine: string;
  time: string;
  text: string;
  file?: string;
  size?: number;
}

/** error — подключение остановлено без повторов (сервер отклонил ключ и т.п.). */
export type ChatConnState = 'off' | 'connecting' | 'online' | 'reconnecting' | 'error';

export interface ChatStatus {
  state: ChatConnState | string;
  error?: string;
}

/** hub_host_id режима «сервер чата — эта машина» (ChatLocalHub в Go). */
export const CHAT_LOCAL_HUB = 'local';

export interface ChatState {
  configured: boolean;
  local: boolean;
  hub_host_id: string;
  hub_name: string;
  hub_address: string;
  display_name: string;
  machine: string;
  last_read_id: string;
  status: ChatStatus;
}

/** Ход передачи вложения: key — id сообщения (download) или локальный путь (upload). */
export interface ChatTransfer {
  key: string;
  op: 'upload' | 'download' | string;
  file_name: string;
  sent: number;
  total: number;
  percent: number;
  done: boolean;
  error?: string;
  path?: string;
}
