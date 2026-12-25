import React, { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react';
import {
  ArrowLeftRight, Clock, Columns2, KeyRound, MessagesSquare, Minus, Plus, RefreshCw, Server, Settings, Square, Tags, Terminal, X,
} from 'lucide-react';
import {
  EventsOn, OnFileDrop, OnFileDropOff, WindowMinimise, WindowToggleMaximise,
} from '../wailsjs/runtime/runtime';
import {
  ExitApp, HideToTray, PreviewImportSSHConfig, SyncSSHConfig, TrayAvailable,
} from '../wailsjs/go/app/App';
import { errorMessage, useSSHStore } from './store/useSSHStore';
import { CrystalLogo } from './components/CrystalLogo';
import { Omnibar } from './components/Omnibar';
import { HostCard } from './components/HostCard';
import { BootstrapModal } from './components/BootstrapModal';
import { KeyVault } from './components/KeyVault';
import { TunnelManager } from './components/TunnelManager';
import { HostForm, hostToDraft, newHostDraft } from './components/HostForm';
import { GroupManager } from './components/GroupManager';
import { CountryPicker } from './components/CountryPicker';
import { BackupPanel } from './components/BackupPanel';
import { AgentAccessPanel } from './components/AgentAccessPanel';
import { ChatPanel } from './components/ChatPanel';
import { selectUnread, useChatStore } from './store/useChatStore';
import { AboutCard, SidebarPromo } from './components/CrystalCorePromo';
import { CloseToTrayDialog, isCloseHintHidden, setCloseHintHidden } from './components/CloseToTrayDialog';
import { SecretClipStatus } from './components/SecretCopy';
import { SidebarUpdateBadge, UpdateCard } from './components/Updater';
import { useUpdateStore } from './store/useUpdateStore';
import { VPS_SETUP_SCRIPT, VpsSetupDialog } from './components/VpsSetupDialog';
import { TransferKeyDialog } from './components/TransferKeyDialog';
import { AuthorizeKeyDialog } from './components/AuthorizeKeyDialog';
import { AutostartCard } from './components/AutostartCard';
import { AppInstallDialog } from './components/AppInstallDialog';
import { HostDraft, ParsedTarget } from './types/ssh';
import { useEscape } from './hooks/useEscape';

type Section = 'hosts' | 'temporary' | 'chat' | 'tunnels' | 'keys' | 'settings';

const DRAG_STYLE = { '--wails-draggable': 'drag' } as React.CSSProperties;
const NO_DRAG_STYLE = { '--wails-draggable': 'no-drag' } as React.CSSProperties;

function hostIdAt(target: EventTarget | null) {
  return target instanceof Element ? target.closest<HTMLElement>('[data-host-id]')?.dataset.hostId : undefined;
}

/** Точка сброса внутри открытого чата: файлы уходят в чат, а не на сервер. */
function isChatDrop(target: EventTarget | null) {
  return target instanceof Element && target.closest('[data-chat-drop]') !== null;
}

// WebKitGTK может представить файлы из файлового менеджера как список URI без типа Files.
function isFileDrag(e: React.DragEvent) {
  return e.dataTransfer.types.includes('Files') || e.dataTransfer.types.includes('text/uri-list');
}

export function App() {
  const {
    hosts, keys, groups, pings, sessions, tunnelsByHost, uploads, selectedHostIds, agentAvailable, agentKeyCount, envFilter,
    loadInitial, refreshPings, setEnvFilter, toggleSelectHost, clearSelection,
    connectHosts, quickConnect, saveAndConnectHost, saveHost, pinHost, deleteHost, uploadFiles,
    saveGroup, deleteGroup, setHostCountry, lookupCountry,
    saveTunnel, deleteTunnel, startTunnel, stopTunnel, openRDP, createTunnels,
    notice, notify, dismissNotice, onSecretCleared, runHostScript,
    onPingEvent, onSessionEvent, onTunnelStatusEvent, onUploadProgressEvent, onGeoEvent, setAgentStatus,
  } = useSSHStore();

  const [activeSection, setActiveSection] = useState<Section>('hosts');
  // Настройки всегда открываются с начала, где карточка «Обновления»:
  // счётчик меняется при каждом открытии, даже если раздел уже активен.
  const [settingsOpenCount, setSettingsOpenCount] = useState(0);
  const settingsRef = useRef<HTMLDivElement>(null);
  const mainRef = useRef<HTMLElement>(null);
  const openSettings = useCallback(() => {
    setActiveSection('settings');
    setSettingsOpenCount((n) => n + 1);
  }, []);
  useLayoutEffect(() => {
    if (activeSection !== 'settings') return;
    settingsRef.current?.scrollTo({ top: 0 });
    if (mainRef.current) mainRef.current.scrollTop = 0;
  }, [activeSection, settingsOpenCount]);
  const [dragTarget, setDragTarget] = useState<EventTarget | null>(null);
  const dropHostId = hostIdAt(dragTarget);
  const chatDropActive = isChatDrop(dragTarget);
  const chatUnread = useChatStore(selectUnread);
  const [tunnelHostFilter, setTunnelHostFilter] = useState('');
  // Bootstrap открывается из Omnibar (адрес), «Ключей» (ключ) или карточки сервера.
  const [bootstrap, setBootstrap] = useState<{ target?: ParsedTarget; keyId?: string; hostId?: string } | null>(null);
  const bootstrapHost = bootstrap?.hostId ? hosts.find((h) => h.id === bootstrap.hostId) ?? null : null;
  const [syncStatus, setSyncStatus] = useState<string | null>(null);
  const [importCount, setImportCount] = useState<number | null>(null);
  const [hostDraft, setHostDraft] = useState<HostDraft | null>(null);
  const [groupsOpen, setGroupsOpen] = useState(false);
  const [countryHostId, setCountryHostId] = useState<string | null>(null);
  const [closeDialogOpen, setCloseDialogOpen] = useState(false);
  const [vpsSetupHostId, setVpsSetupHostId] = useState<string | null>(null);
  const vpsSetupHost = vpsSetupHostId ? hosts.find((h) => h.id === vpsSetupHostId) : undefined;
  const [transferHostId, setTransferHostId] = useState<string | null>(null);
  const transferHost = transferHostId ? hosts.find((h) => h.id === transferHostId) : undefined;
  const [authorizeHostId, setAuthorizeHostId] = useState<string | null>(null);
  const authorizeHost = authorizeHostId ? hosts.find((h) => h.id === authorizeHostId) : undefined;
  const [appInstallHostId, setAppInstallHostId] = useState<string | null>(null);
  const appInstallHost = appInstallHostId ? hosts.find((h) => h.id === appInstallHostId) : undefined;
  const [trayAvailable, setTrayAvailable] = useState(false);
  const [closeHintHidden, setCloseHintHiddenState] = useState(isCloseHintHidden);

  useEscape(() => setGroupsOpen(false), groupsOpen);

  // Крестик и Alt+F4 (через BeforeClose → ui:close_requested) прячут окно в трей.
  const requestClose = useCallback(async () => {
    let tray = false;
    try { tray = await TrayAvailable(); } catch { /* backend недоступен — выходим */ }
    if (!tray) { ExitApp(); return; }
    if (isCloseHintHidden()) { HideToTray(); return; }
    setCloseDialogOpen(true);
  }, []);

  useEffect(() => {
    loadInitial();
    const offPing = EventsOn('host:ping', (res: any) => onPingEvent(res.host_id, res.online, res.latency_ms));
    const offSession = EventsOn('session:update', (msg: any) => onSessionEvent(msg.type, msg.session_id, msg.host_id));
    const offTunnel = EventsOn('tunnel:status', (st: any) => onTunnelStatusEvent(st.tunnel_id, st.state, st.active_conns, st.last_error));
    const offSftp = EventsOn('sftp:progress', (p: any) => onUploadProgressEvent(p.host_id, p.percent, p.done, Boolean(p.error)));
    const offAgent = EventsOn('agent:status', (st: any) => setAgentStatus(Boolean(st?.available), Number(st?.keys ?? 0)));
    const offClose = EventsOn('ui:close_requested', () => { requestClose(); });
    const offClip = EventsOn('clipboard:cleared', () => onSecretCleared());
    const offGeo = EventsOn('host:geo', (g: { host_id: string; hostname: string; country_code: string }) => onGeoEvent(g.host_id, g.hostname, g.country_code));
    const offUpd = EventsOn('update:progress', (p: any) => useUpdateStore.getState().onProgress(p.done, p.total));
    TrayAvailable().then(setTrayAvailable).catch(() => setTrayAvailable(false));

    useChatStore.getState().load();
    const offChatMsgs = EventsOn('chat:messages', (msgs: any) => useChatStore.getState().onMessages(msgs ?? []));
    const offChatStatus = EventsOn('chat:status', (st: any) => useChatStore.getState().onStatus(st));
    const offChatProgress = EventsOn('chat:progress', (p: any) => useChatStore.getState().onProgress(p));
    // Окно вернулось из трея с открытым чатом — пришедшее за это время прочитано.
    const onVisibility = () => {
      const c = useChatStore.getState();
      if (document.visibilityState === 'visible' && c.visible) c.markRead();
    };
    document.addEventListener('visibilitychange', onVisibility);

    // Пути берём только из нативного события Wails; цель — карточка в точке сброса.
    OnFileDrop((x, y, paths) => {
      setDragTarget(null);
      const target = document.elementFromPoint(x, y);
      const files = paths.filter(Boolean);
      if (files.length === 0) return;
      if (isChatDrop(target)) { useChatStore.getState().sendFiles(files); return; }
      const hostId = hostIdAt(target);
      if (hostId) uploadFiles(hostId, files);
    }, false);

    const handleKeyDown = (e: KeyboardEvent) => { if (e.key === 'Escape') clearSelection(); };
    window.addEventListener('keydown', handleKeyDown);

    return () => {
      offPing(); offSession(); offTunnel(); offSftp(); offAgent(); offClose(); offClip(); offUpd(); offGeo();
      offChatMsgs(); offChatStatus(); offChatProgress();
      document.removeEventListener('visibilitychange', onVisibility);
      OnFileDropOff();
      window.removeEventListener('keydown', handleKeyDown);
    };
  }, []);

  useEffect(() => {
    useChatStore.getState().setVisible(activeSection === 'chat');
  }, [activeSection]);

  // Фоновая проверка обновлений: при запуске и раз в 6 часов (окно в трее живёт долго).
  useEffect(() => {
    const run = () => { if (useUpdateStore.getState().autoCheck) useUpdateStore.getState().check(true); };
    const first = setTimeout(run, 4000);
    const every = setInterval(run, 6 * 60 * 60 * 1000);
    return () => { clearTimeout(first); clearInterval(every); };
  }, []);

  useEffect(() => {
    if (!notice) return;
    const t = setTimeout(dismissNotice, notice.kind === 'error' ? 8000 : 4000);
    return () => clearTimeout(t);
  }, [notice]);

  const runSync = async () => {
    try {
      await SyncSSHConfig();
      setSyncStatus('Конфиг успешно обновлён');
      setTimeout(() => setSyncStatus(null), 3000);
    } catch (err) {
      notify('error', `Экспорт в ~/.ssh/config: ${errorMessage(err)}`);
    }
  };

  const runImportPreview = async () => {
    try {
      const found = await PreviewImportSSHConfig();
      setImportCount(found?.length ?? 0);
    } catch (err) {
      notify('error', `Чтение ~/.ssh/config: ${errorMessage(err)}`);
    }
  };

  const sessionCountByHost = useMemo(() => {
    const counts: Record<string, number> = {};
    for (const hostId of Object.values(sessions)) counts[hostId] = (counts[hostId] || 0) + 1;
    return counts;
  }, [sessions]);

  const tunnelsCount = useMemo(() => Object.values(tunnelsByHost).flat().length, [tunnelsByHost]);

  const activeTunnelsCount = useMemo(
    () => Object.values(tunnelsByHost).flat().filter((t) => t.state === 'active').length,
    [tunnelsByHost]
  );

  const visibleHosts = useMemo(() => {
    let list = hosts.filter((h) => (activeSection === 'temporary' ? h.is_temporary : !h.is_temporary));
    if (envFilter !== null) list = list.filter((h) => h.env_tag === envFilter);
    return list;
  }, [hosts, envFilter, activeSection]);

  const keyNameMap = useMemo(() => {
    const map: Record<string, string> = {};
    for (const k of keys) map[k.id] = k.name;
    return map;
  }, [keys]);

  const groupColorMap = useMemo(() => new Map(groups.map((g) => [g.name, g.color])), [groups]);

  const countryHost = countryHostId ? hosts.find((h) => h.id === countryHostId) : undefined;

  const handleFileDrag = (e: React.DragEvent) => {
    if (!isFileDrag(e)) return;
    e.preventDefault();
    e.dataTransfer.dropEffect = 'copy';
    setDragTarget(e.target);
  };

  return (
    <div
      className="flex h-screen w-screen flex-col overflow-hidden bg-transparent text-neutral-900 dark:text-neutral-100"
      onDragEnter={handleFileDrag}
      onDragOver={handleFileDrag}
      onDragLeave={(e) => {
        // При переходе между дочерними элементами dragleave старой цели может
        // прийти после dragenter новой, а relatedTarget в WebKit бывает пустым.
        setDragTarget((current) => current === e.target ? null : current);
      }}
      onDrop={(e) => {
        if (isFileDrag(e)) e.preventDefault();
        setDragTarget(null);
      }}
    >
      <header style={DRAG_STYLE} className="flex h-12 shrink-0 items-center justify-between gap-4 border-b border-black/10 px-4 dark:border-white/10">
        <div className="flex items-center gap-2 text-xs font-semibold tracking-tight">
          <CrystalLogo className="h-5 w-5 shrink-0" />
          <span>Crystal-Core SSH Manager</span>
        </div>

        <div style={NO_DRAG_STYLE} className="flex flex-1 justify-center">
          <Omnibar
            hosts={hosts}
            keys={keys}
            onConnectHost={(id, mode) => connectHosts([id], mode)}
            onQuickConnect={(target, keyId, mode) => quickConnect(target, keyId, mode)}
            onStartBootstrap={(target) => setBootstrap({ target })}
          />
        </div>

        <div style={NO_DRAG_STYLE} className="flex items-center gap-1">
          <button onClick={WindowMinimise} className="rounded-md p-1.5 text-neutral-500 hover:bg-black/5 dark:hover:bg-white/10"><Minus className="h-3.5 w-3.5" /></button>
          <button onClick={WindowToggleMaximise} className="rounded-md p-1.5 text-neutral-500 hover:bg-black/5 dark:hover:bg-white/10"><Square className="h-3 w-3" /></button>
          <button onClick={requestClose} title={trayAvailable ? 'Свернуть в трей' : 'Закрыть'} aria-label={trayAvailable ? 'Свернуть в трей' : 'Закрыть'} className="rounded-md p-1.5 text-neutral-500 hover:bg-red-500 hover:text-white"><X className="h-3.5 w-3.5" /></button>
        </div>
      </header>

      <div className="flex min-h-0 flex-1">
        <aside className="flex w-48 shrink-0 flex-col justify-between border-r border-black/10 p-2.5 dark:border-white/10">
          <nav className="space-y-1 text-xs font-medium">
            <SidebarItem icon={<Server className="h-4 w-4" />} label="Все серверы" active={activeSection === 'hosts'} count={hosts.filter((h) => !h.is_temporary).length} onClick={() => setActiveSection('hosts')} />
            <SidebarItem icon={<Clock className="h-4 w-4" />} label="Временные" active={activeSection === 'temporary'} count={hosts.filter((h) => h.is_temporary).length} onClick={() => setActiveSection('temporary')} />
            <SidebarItem icon={<MessagesSquare className="h-4 w-4" />} label="Чат" active={activeSection === 'chat'} count={chatUnread} highlight onClick={() => setActiveSection('chat')} />
            <div className="my-2 border-t border-black/10 dark:border-white/10" />
            <SidebarItem icon={<ArrowLeftRight className="h-4 w-4" />} label="Туннели" active={activeSection === 'tunnels'} count={tunnelsCount} onClick={() => { setTunnelHostFilter(''); setActiveSection('tunnels'); }} />
            <SidebarItem icon={<KeyRound className="h-4 w-4" />} label="Ключи" active={activeSection === 'keys'} count={keys.length} onClick={() => setActiveSection('keys')} />
          </nav>
          <div className="text-xs font-medium">
            <SidebarUpdateBadge onOpen={openSettings} />
            <SidebarPromo />
            <SidebarItem icon={<Settings className="h-4 w-4" />} label="Настройки" active={activeSection === 'settings'} onClick={openSettings} />
          </div>
        </aside>

        <main ref={mainRef} className="relative flex min-w-0 flex-1 flex-col overflow-hidden">
          {activeSection === 'keys' && <KeyVault keys={keys} onRefresh={loadInitial} onInstallKey={(keyId) => setBootstrap({ keyId })} />}

          {activeSection === 'chat' && <ChatPanel hosts={hosts} dropActive={chatDropActive} />}

          {activeSection === 'tunnels' && (
            <TunnelManager
              hosts={hosts}
              tunnelsByHost={tunnelsByHost}
              hostFilter={tunnelHostFilter}
              onHostFilterChange={setTunnelHostFilter}
              onSave={saveTunnel}
              onDelete={deleteTunnel}
              onStart={startTunnel}
              onStop={stopTunnel}
              onOpenRDP={openRDP}
              onCreateMany={createTunnels}
              onTransferKey={setTransferHostId}
            />
          )}

          {activeSection === 'settings' && (
            <div ref={settingsRef} className="min-h-0 max-w-xl flex-1 space-y-4 overflow-y-auto p-5">
              <h1 className="text-base font-semibold">Настройки</h1>
              {/* «Обновления» всегда первыми: к ним ведёт и плашка из сайдбара. */}
              <UpdateCard />
              <AutostartCard />
              <div className="rounded-xl border border-black/10 bg-white/65 p-4 backdrop-blur-md dark:border-white/10 dark:bg-neutral-900/60">
                <div className="text-sm font-medium">Синхронизация с ~/.ssh/config</div>
                <p className="mt-1 text-xs text-neutral-500">
                  Экспортирует постоянные серверы в изолированный блок # BEGIN CRYSTAL-CORE SSH MANAGER для VS Code Remote-SSH, Git и PowerShell.
                </p>
                <div className="mt-3 flex items-center gap-2">
                  <button onClick={runSync} className="rounded-lg bg-blue-600 px-3 py-1.5 text-xs font-medium text-white hover:bg-blue-500">
                    Экспортировать в ~/.ssh/config
                  </button>
                  <button onClick={runImportPreview} className="rounded-lg border border-black/10 px-3 py-1.5 text-xs font-medium hover:bg-black/5 dark:border-white/10 dark:hover:bg-white/10">
                    Проверить импорт
                  </button>
                </div>
                {syncStatus && <p className="mt-2 text-xs text-emerald-600 dark:text-emerald-400">{syncStatus}</p>}
                {importCount !== null && <p className="mt-2 text-xs text-neutral-500">Найдено пользовательских хостов: {importCount}</p>}
              </div>

              <div className="rounded-xl border border-black/10 bg-white/65 p-4 backdrop-blur-md dark:border-white/10 dark:bg-neutral-900/60">
                <div className="text-sm font-medium">Группы серверов</div>
                <p className="mt-1 text-xs text-neutral-500">
                  Свои группы для фильтра и цветовой полоски карточек. Встроенные prod/stage/dev/infra можно перекрасить, но не удалить.
                </p>
                <div className="mt-3">
                  <GroupManager groups={groups} onSave={saveGroup} onDelete={deleteGroup} />
                </div>
              </div>

              <AgentAccessPanel hosts={hosts} />

              <AboutCard />

              <BackupPanel onImported={loadInitial} notify={notify} />

              {trayAvailable && (
                <div className="rounded-xl border border-black/10 bg-white/65 p-4 backdrop-blur-md dark:border-white/10 dark:bg-neutral-900/60">
                  <div className="text-sm font-medium">Закрытие окна</div>
                  <p className="mt-1 text-xs text-neutral-500">
                    Крестик сворачивает приложение в трей — туннели продолжают работать. Полностью выйти можно через «Выход» в меню значка в трее.
                  </p>
                  <label className="mt-3 flex cursor-pointer items-center gap-2 text-xs">
                    <input
                      type="checkbox"
                      checked={!closeHintHidden}
                      onChange={(e) => { setCloseHintHidden(!e.target.checked); setCloseHintHiddenState(!e.target.checked); }}
                    />
                    Показывать подсказку при закрытии
                  </label>
                </div>
              )}
            </div>
          )}

          {(activeSection === 'hosts' || activeSection === 'temporary') && (
            <>
              <div className="flex items-center justify-between gap-3 px-5 py-3">
                <div className="flex min-w-0 flex-wrap items-center gap-1.5">
                  <button onClick={() => setEnvFilter(null)} className={`rounded-md px-2.5 py-1 text-xs font-medium capitalize transition ${envFilter === null ? 'bg-blue-600 text-white' : 'bg-black/5 text-neutral-600 hover:bg-black/10 dark:bg-white/5 dark:text-neutral-300'}`}>
                    Все
                  </button>
                  {groups.map((g) => (
                    <button
                      key={g.name}
                      onClick={() => setEnvFilter(g.name)}
                      className={`flex items-center gap-1.5 rounded-md px-2.5 py-1 text-xs font-medium transition ${
                        envFilter === g.name ? 'bg-blue-600 text-white' : 'bg-black/5 text-neutral-600 hover:bg-black/10 dark:bg-white/5 dark:text-neutral-300'
                      }`}
                    >
                      <span className="h-1.5 w-1.5 rounded-full" style={{ backgroundColor: g.color }} />
                      {g.name}
                    </button>
                  ))}
                  <button
                    onClick={() => setGroupsOpen(true)}
                    title="Создать группу или изменить цвет"
                    className="flex items-center gap-1 rounded-md px-2 py-1 text-xs font-medium text-neutral-500 hover:bg-black/5 hover:text-neutral-800 dark:text-neutral-400 dark:hover:bg-white/10 dark:hover:text-neutral-100"
                  >
                    <Tags className="h-3.5 w-3.5" /> Группы
                  </button>
                </div>
                <div className="flex items-center gap-1.5">
                  <button onClick={refreshPings} title="Обновить пинг" aria-label="Обновить пинг" className="flex items-center gap-1.5 whitespace-nowrap rounded-md bg-black/5 px-2.5 py-1 text-xs text-neutral-600 hover:bg-black/10 dark:bg-white/5 dark:text-neutral-300">
                    <RefreshCw className="h-3.5 w-3.5" /> <span className="hidden lg:inline">Обновить пинг</span>
                  </button>
                  <button
                    onClick={() => setHostDraft({ ...newHostDraft(keys, groups), is_temporary: activeSection === 'temporary' })}
                    className="flex items-center gap-1.5 whitespace-nowrap rounded-md bg-blue-600 px-2.5 py-1 text-xs font-medium text-white hover:bg-blue-500"
                  >
                    <Plus className="h-3.5 w-3.5" /> Добавить сервер
                  </button>
                </div>
              </div>

              <div className="grid flex-1 grid-cols-1 content-start gap-3 overflow-y-auto px-5 pb-20 sm:grid-cols-2 lg:grid-cols-3">
                {visibleHosts.map((host) => (
                  <HostCard
                    key={host.id}
                    host={host}
                    keyName={host.key_id ? keyNameMap[host.key_id] : undefined}
                    pingMs={pings[host.id]}
                    activeSessions={sessionCountByHost[host.id] || 0}
                    tunnels={tunnelsByHost[host.id] || []}
                    isSelected={selectedHostIds.includes(host.id)}
                    isDropTarget={dropHostId === host.id}
                    groupColor={groupColorMap.get(host.env_tag) ?? '#69797E'}
                    uploadProgress={uploads[host.id]}
                    onSelect={toggleSelectHost}
                    onConnect={(id) => connectHosts([id], 'tabs')}
                    onPinTemporary={pinHost}
                    onOpenTunnels={(id) => { setTunnelHostFilter(id); setActiveSection('tunnels'); }}
                    onEdit={() => setHostDraft(hostToDraft(host))}
                    onBootstrap={host.jump_host_id ? undefined : (id) => setBootstrap({ hostId: id })}
                    onTransferKey={host.key_id && !host.jump_host_id ? setTransferHostId : undefined}
                    onAuthorizeKey={host.key_id && !host.jump_host_id ? setAuthorizeHostId : undefined}
                    onVpsSetup={setVpsSetupHostId}
                    onAppInstall={setAppInstallHostId}
                    onOpenRDP={openRDP}
                    onPickCountry={setCountryHostId}
                    onDelete={deleteHost}
                  />
                ))}
              </div>

              {selectedHostIds.length >= 2 && (
                <div className="absolute bottom-4 left-1/2 z-30 flex -translate-x-1/2 items-center gap-2 rounded-xl border border-black/15 bg-white/95 px-3.5 py-2 shadow-xl backdrop-blur-xl dark:border-white/15 dark:bg-neutral-900/95">
                  <span className="text-xs font-medium text-neutral-500">Выбрано: {selectedHostIds.length}</span>
                  <button onClick={() => connectHosts(selectedHostIds, 'tabs')} className="flex items-center gap-1.5 rounded-lg bg-blue-600 px-3 py-1.5 text-xs font-medium text-white hover:bg-blue-500">
                    <Terminal className="h-3.5 w-3.5" /> Во вкладках
                  </button>
                  <button onClick={() => connectHosts(selectedHostIds, 'split')} className="flex items-center gap-1.5 rounded-lg bg-black/10 px-3 py-1.5 text-xs font-medium dark:bg-white/10">
                    <Columns2 className="h-3.5 w-3.5" /> В сплит-панелях
                  </button>
                  <button onClick={clearSelection} className="rounded-lg p-1.5 text-neutral-400 hover:bg-black/5"><X className="h-3.5 w-3.5" /></button>
                </div>
              )}
            </>
          )}
        </main>
      </div>

      <footer className="flex h-7 shrink-0 items-center justify-between border-t border-black/10 px-4 text-[11px] text-neutral-500 dark:border-white/10 dark:text-neutral-400">
        <div className="flex items-center gap-2">
          <span className={`h-2 w-2 rounded-full ${agentAvailable ? 'bg-emerald-500' : 'bg-red-500'}`} />
          <span>ssh-agent: {agentAvailable ? `Активен · ключей в агенте: ${agentKeyCount}` : 'Не запущен'}</span>
        </div>
        <div className="flex items-center gap-4">
          <SecretClipStatus />
          <span>Активных сессий: {Object.keys(sessions).length}</span>
          <span>Активных туннелей: {activeTunnelsCount}</span>
        </div>
      </footer>

      {notice && (
        <div
          role="status"
          onClick={dismissNotice}
          className={`fixed bottom-10 right-4 z-[60] max-w-sm cursor-pointer rounded-lg border px-3.5 py-2.5 text-xs shadow-xl backdrop-blur-xl ${
            notice.kind === 'error'
              ? 'border-red-500/30 bg-red-50/95 text-red-800 dark:bg-red-950/90 dark:text-red-200'
              : 'border-black/10 bg-white/95 text-neutral-800 dark:border-white/10 dark:bg-neutral-900/95 dark:text-neutral-100'
          }`}
        >
          {notice.text}
        </div>
      )}

      {groupsOpen && (
        <div className="fixed inset-0 z-[65] flex items-center justify-center bg-black/40 p-4 backdrop-blur-sm" onMouseDown={() => setGroupsOpen(false)}>
          <div
            role="dialog"
            aria-modal="true"
            aria-labelledby="groups-dialog-title"
            onMouseDown={(e) => e.stopPropagation()}
            className="max-h-full w-full max-w-md overflow-y-auto rounded-2xl border border-black/10 bg-white/95 p-4 shadow-2xl dark:border-white/10 dark:bg-neutral-900/95"
          >
            <div className="mb-3 flex items-center justify-between">
              <div>
                <h2 id="groups-dialog-title" className="text-sm font-semibold">Группы серверов</h2>
                <p className="text-[11px] text-neutral-500">Своя группа появится в фильтре и на карточках.</p>
              </div>
              <button type="button" onClick={() => setGroupsOpen(false)} aria-label="Закрыть" className="rounded-lg p-1.5 text-neutral-400 hover:bg-black/5 dark:hover:bg-white/10">
                <X className="h-4 w-4" />
              </button>
            </div>
            <GroupManager groups={groups} onSave={saveGroup} onDelete={deleteGroup} />
          </div>
        </div>
      )}

      {countryHost && (
        <CountryPicker
          code={countryHost.country_code}
          locked={countryHost.country_locked}
          hostName={`${countryHost.name} · ${countryHost.hostname}`}
          onClose={() => setCountryHostId(null)}
          onPick={(code, locked) => {
            void setHostCountry(countryHost.id, code, locked);
            setCountryHostId(null);
          }}
        />
      )}

      {transferHost && (
        <TransferKeyDialog
          host={transferHost}
          keyName={transferHost.key_id ? keyNameMap[transferHost.key_id] : undefined}
          onClose={() => setTransferHostId(null)}
          onDone={async (message) => {
            setTransferHostId(null);
            notify('info', message);
            await loadInitial();
          }}
        />
      )}

      {authorizeHost && <AuthorizeKeyDialog host={authorizeHost} onClose={() => setAuthorizeHostId(null)} />}

      {vpsSetupHost && (
        <VpsSetupDialog
          host={vpsSetupHost}
          onCancel={() => setVpsSetupHostId(null)}
          onRun={() => runHostScript(vpsSetupHost.id, VPS_SETUP_SCRIPT)}
        />
      )}

      {appInstallHost && (
        <AppInstallDialog
          host={appInstallHost}
          onCancel={() => setAppInstallHostId(null)}
          onRunScript={(script) => runHostScript(appInstallHost.id, script)}
        />
      )}

      {closeDialogOpen && (
        <CloseToTrayDialog
          onCancel={() => setCloseDialogOpen(false)}
          onExit={() => { setCloseDialogOpen(false); ExitApp(); }}
          onHide={() => { setCloseDialogOpen(false); setCloseHintHiddenState(isCloseHintHidden()); HideToTray(); }}
        />
      )}

      {hostDraft && (
        <HostForm
          initial={hostDraft}
          hosts={hosts}
          keys={keys}
          groups={groups}
          runningTunnels={(hostDraft.id ? tunnelsByHost[hostDraft.id] ?? [] : []).filter((t) => t.state !== 'stopped' && t.state !== 'error').length}
          onCancel={() => setHostDraft(null)}
          onCreateGroup={(name, color) => saveGroup({ name, color })}
          onDetectCountry={lookupCountry}
          onSubmit={async (draft, updateCountry) => {
            await saveHost(draft, updateCountry);
            setHostDraft(null);
            notify('info', draft.id ? `Сервер «${draft.name}» сохранён` : `Сервер «${draft.name}» добавлен`);
          }}
        />
      )}

      <BootstrapModal
        isOpen={bootstrap !== null}
        keys={keys}
        groups={groups}
        initialTarget={bootstrap?.target ?? null}
        initialKeyId={bootstrap?.keyId}
        host={bootstrapHost}
        onAssignKey={async (hostId, keyId) => {
          const h = hosts.find((x) => x.id === hostId);
          if (!h) throw new Error('сервер удалён');
          await saveHost({ ...hostToDraft(h), key_id: keyId }, false);
        }}
        onConnectHost={(id) => connectHosts([id], 'tabs')}
        onClose={() => setBootstrap(null)}
        onKeysChanged={loadInitial}
        onSaveAndConnect={async (data) => {
          setBootstrap(null);
          await saveAndConnectHost(data);
        }}
      />
    </div>
  );
}

function SidebarItem({
  icon, label, active, count, highlight, onClick,
}: {
  icon: React.ReactNode; label: string; active?: boolean; count?: number;
  /** Счётчик — непрочитанные: выделяем цветом и ограничиваем 99+. */
  highlight?: boolean; onClick?: () => void;
}) {
  return (
    <button
      type="button"
      onClick={onClick}
      className={`flex w-full items-center justify-between rounded-lg px-2.5 py-2 transition ${
        active ? 'bg-black/10 text-neutral-900 dark:bg-white/10 dark:text-white' : 'text-neutral-600 hover:bg-black/5 dark:text-neutral-400 dark:hover:bg-white/5'
      }`}
    >
      <span className="flex items-center gap-2">{icon}{label}</span>
      {count !== undefined && count > 0 && (
        highlight
          ? <span aria-label={`Непрочитанных: ${count}`} className="rounded-full bg-blue-600 px-1.5 py-0.5 text-[10px] font-semibold text-white">{count > 99 ? '99+' : count}</span>
          : <span className="rounded bg-black/5 px-1.5 py-0.5 text-[10px] dark:bg-white/10">{count}</span>
      )}
    </button>
  );
}

export default App;
