package app

import (
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"ssh-launcher/internal/db"
)

const groupNameMaxLen = 40

// GroupInput — создание (OriginalName пуст) или изменение группы.
type GroupInput struct {
	OriginalName string `json:"original_name"`
	Name         string `json:"name"`
	Color        string `json:"color"`
}

func (a *App) ListGroups() ([]db.HostGroup, error) {
	if err := a.ready(); err != nil {
		return nil, err
	}
	return a.store.Groups.List(a.ctx)
}

func (a *App) SaveGroup(in GroupInput) (*db.HostGroup, error) {
	if err := a.ready(); err != nil {
		return nil, err
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return nil, errors.New("Введите название группы")
	}
	if utf8.RuneCountInString(name) > groupNameMaxLen {
		return nil, fmt.Errorf("Название группы длиннее %d символов", groupNameMaxLen)
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f {
			return nil, errors.New("Название группы содержит недопустимые символы")
		}
	}
	color := strings.TrimSpace(in.Color)
	if !tabColorRe.MatchString(color) {
		return nil, errors.New("Неверный цвет группы")
	}

	original := strings.TrimSpace(in.OriginalName)
	if original == "" {
		g := &db.HostGroup{Name: name, Color: color}
		if err := a.store.Groups.Create(a.ctx, g); err != nil {
			if errors.Is(err, db.ErrGroupExists) {
				return nil, fmt.Errorf("Группа «%s» уже существует", name)
			}
			return nil, err
		}
		return a.store.Groups.Get(a.ctx, name)
	}

	if _, err := a.store.Groups.Update(a.ctx, original, name, color); err != nil {
		switch {
		case errors.Is(err, db.ErrGroupBuiltin):
			return nil, errors.New("Встроенную группу нельзя переименовать, но цвет менять можно")
		case errors.Is(err, db.ErrGroupExists):
			return nil, fmt.Errorf("Группа «%s» уже существует", name)
		case errors.Is(err, db.ErrGroupNotFound):
			return nil, errors.New("Группа не найдена")
		default:
			return nil, err
		}
	}
	return a.store.Groups.Get(a.ctx, name)
}

// DeleteGroup удаляет пользовательскую группу и возвращает число серверов,
// перенесённых в dev.
func (a *App) DeleteGroup(name string) (int, error) {
	if err := a.ready(); err != nil {
		return 0, err
	}
	moved, err := a.store.Groups.Delete(a.ctx, strings.TrimSpace(name))
	if err != nil {
		switch {
		case errors.Is(err, db.ErrGroupBuiltin):
			return 0, errors.New("Встроенную группу удалить нельзя")
		case errors.Is(err, db.ErrGroupNotFound):
			return 0, errors.New("Группа не найдена")
		}
		return 0, err
	}
	return moved, nil
}
