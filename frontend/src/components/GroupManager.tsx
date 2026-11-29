import React, { useState } from 'react';
import { Check, Loader2, Pencil, Plus, Trash2, X } from 'lucide-react';
import { GroupDraft, GROUP_COLORS, errorMessage } from '../store/useSSHStore';
import { HostGroup } from '../types/ssh';

interface GroupManagerProps {
  groups: HostGroup[];
  onSave: (draft: GroupDraft) => Promise<HostGroup>;
  onDelete: (name: string) => Promise<number>;
}

const inputClass =
  'w-full rounded-lg border border-black/10 bg-black/[0.03] px-2.5 py-1.5 text-xs outline-none focus:border-blue-500 dark:border-white/10 dark:bg-neutral-800 dark:text-white';

export const GroupManager: React.FC<GroupManagerProps> = ({ groups, onSave, onDelete }) => {
  const [newName, setNewName] = useState('');
  const [newColor, setNewColor] = useState(GROUP_COLORS[4]);
  const [editing, setEditing] = useState<string | null>(null);
  const [editName, setEditName] = useState('');
  const [editColor, setEditColor] = useState('');
  const [confirmDelete, setConfirmDelete] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const run = async (action: () => Promise<unknown>) => {
    setBusy(true);
    setError(null);
    try {
      await action();
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  };

  const create = () =>
    run(async () => {
      if (!newName.trim()) return;
      await onSave({ name: newName, color: newColor });
      setNewName('');
    });

  const saveEdit = (group: HostGroup) =>
    run(async () => {
      await onSave({
        original_name: group.name,
        name: editName,
        color: editColor,
      });
      setEditing(null);
    });

  const remove = (group: HostGroup) =>
    run(async () => {
      await onDelete(group.name);
      setConfirmDelete(null);
    });

  const startEdit = (group: HostGroup) => {
    setEditing(group.name);
    setEditName(group.name);
    setEditColor(group.color);
    setConfirmDelete(null);
  };

  return (
    <div className="space-y-2.5">
      <div className="space-y-1">
        {groups.map((group) =>
          editing === group.name ? (
            <div key={group.name} className="space-y-2 rounded-lg border border-black/10 p-2 dark:border-white/10">
              <div className="flex items-center gap-2">
                <input
                  type="text"
                  autoFocus
                  value={editName}
                  maxLength={40}
                  disabled={group.builtin}
                  onChange={(e) => setEditName(e.target.value)}
                  title={group.builtin ? 'Встроенную группу нельзя переименовать' : undefined}
                  className={inputClass}
                />
                <button
                  type="button"
                  onClick={() => saveEdit(group)}
                  disabled={busy || !editName.trim()}
                  className="rounded-lg bg-blue-600 p-1.5 text-white hover:bg-blue-500 disabled:opacity-50"
                  aria-label="Сохранить группу"
                >
                  <Check className="h-3.5 w-3.5" />
                </button>
                <button type="button" onClick={() => setEditing(null)} className="rounded-lg p-1.5 text-neutral-400 hover:bg-black/5 dark:hover:bg-white/10" aria-label="Отмена">
                  <X className="h-3.5 w-3.5" />
                </button>
              </div>
              <ColorRow value={editColor} onChange={setEditColor} />
            </div>
          ) : (
            <div key={group.name} className="flex items-center gap-2 rounded-lg px-1.5 py-1 hover:bg-black/5 dark:hover:bg-white/5">
              <span className="h-2.5 w-2.5 shrink-0 rounded-full" style={{ backgroundColor: group.color }} />
              <span className="min-w-0 flex-1 truncate text-xs font-medium">{group.name}</span>
              {group.builtin && (
                <span className="rounded bg-black/5 px-1.5 py-0.5 text-[10px] text-neutral-500 dark:bg-white/10 dark:text-neutral-400">встроенная</span>
              )}
              <span className="whitespace-nowrap text-[11px] tabular-nums text-neutral-500">{group.host_count}</span>
              <button type="button" onClick={() => startEdit(group)} className="rounded p-1 text-neutral-400 hover:bg-black/5 hover:text-neutral-700 dark:hover:bg-white/10 dark:hover:text-neutral-200" title="Цвет и название" aria-label="Изменить группу">
                <Pencil className="h-3 w-3" />
              </button>
              {!group.builtin && (
                <button
                  type="button"
                  onClick={() => setConfirmDelete(confirmDelete === group.name ? null : group.name)}
                  className={`flex items-center gap-1 rounded px-1 py-1 text-[11px] font-medium transition ${
                    confirmDelete === group.name ? 'bg-red-600 text-white' : 'text-neutral-400 hover:bg-red-500/15 hover:text-red-600'
                  }`}
                  title="Удалить группу"
                >
                  <Trash2 className="h-3 w-3" />
                  {confirmDelete === group.name && 'Удалить?'}
                </button>
              )}
              {confirmDelete === group.name && (
                <div className="flex items-center gap-2 rounded-lg bg-red-500/10 px-2 py-1 text-[11px] text-red-700 dark:text-red-300">
                  <span>Серверы перейдут в dev</span>
                  <button type="button" onClick={() => remove(group)} disabled={busy} className="font-medium underline disabled:opacity-50">
                    Да
                  </button>
                </div>
              )}
            </div>
          )
        )}
      </div>

      <div className="rounded-lg border border-black/10 p-2 dark:border-white/10">
        <div className="flex items-center gap-2">
          <input
            type="text"
            value={newName}
            maxLength={40}
            onChange={(e) => setNewName(e.target.value)}
            onKeyDown={(e) => { if (e.key === 'Enter') { e.preventDefault(); void create(); } }}
            placeholder="Новая группа, например «Клиенты»"
            className={inputClass}
          />
          <button
            type="button"
            onClick={create}
            disabled={busy || !newName.trim()}
            className="flex shrink-0 items-center gap-1 rounded-lg bg-blue-600 px-2.5 py-1.5 text-xs font-medium text-white hover:bg-blue-500 disabled:opacity-50"
          >
            {busy ? <Loader2 className="h-3 w-3 animate-spin" /> : <Plus className="h-3 w-3" />}
            Создать
          </button>
        </div>
        <div className="mt-2">
          <ColorRow value={newColor} onChange={setNewColor} />
        </div>
      </div>

      {error && <p role="alert" className="text-[11px] text-red-600 dark:text-red-400">{error}</p>}
    </div>
  );
};

function ColorRow({ value, onChange }: { value: string; onChange: (color: string) => void }) {
  return (
    <div className="flex flex-wrap items-center gap-1.5">
      {GROUP_COLORS.map((color) => (
        <button
          key={color}
          type="button"
          aria-label={`Цвет ${color}`}
          onClick={() => onChange(color)}
          className={`h-5 w-5 rounded-full border-2 transition ${value === color ? 'border-neutral-900 dark:border-white' : 'border-transparent'}`}
          style={{ backgroundColor: color }}
        />
      ))}
    </div>
  );
}
