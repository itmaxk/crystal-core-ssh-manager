package chat

import (
	"context"
	"crypto/rand"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	// RootDirName — каталог чата в домашнем каталоге пользователя на hub.
	RootDirName = "crystal-core-chat"
	// HelperName — shell-хелпер для агентов на сервере.
	HelperName = "cc-chat"

	maxCached       = 1000
	defaultPoll     = 2 * time.Second
	fullScanEvery   = 30 * time.Second
	rescansOnChange = 3
)

//go:embed cc-chat.sh
var helperScript []byte

// HelperScript возвращает текст cc-chat (для тестов и предпросмотра).
func HelperScript() []byte { return helperScript }

// ErrOffline — hub сейчас недоступен.
var ErrOffline = errors.New("чат не подключён к серверу")

// Status — состояние подключения к hub.
type Status struct {
	State string `json:"state"` // connecting | online | reconnecting
	Error string `json:"error,omitempty"`
}

// Progress — ход передачи вложения.
type Progress struct {
	Key      string `json:"key"` // id сообщения (download) или локальный путь (upload)
	Op       string `json:"op"`  // upload | download
	FileName string `json:"file_name"`
	Sent     int64  `json:"sent"`
	Total    int64  `json:"total"`
	Percent  int    `json:"percent"`
	Done     bool   `json:"done"`
	Error    string `json:"error,omitempty"`
	Path     string `json:"path,omitempty"`
}

type HubConfig struct {
	Connect      Connector
	PollInterval time.Duration
	OnMessages   func([]Message)
	OnStatus     func(Status)
	Logf         func(format string, args ...any)
	// PermanentError: непустой текст — ошибку подключения повтор не
	// исправит; hub переходит в состояние "error" с этим текстом и больше не
	// переподключается (до перезапуска).
	PermanentError func(error) string
}

// Hub держит подключение к общему серверу и кэш последних сообщений.
type Hub struct {
	cfg HubConfig

	mu      sync.Mutex
	conn    Conn
	root    string
	msgs    []Message
	seen    map[string]bool
	status  Status
	changed chan struct{}

	// Состояние опроса — только из горутины run.
	loaded   bool
	lastMod  time.Time
	rescans  int
	lastFull time.Time

	cancel context.CancelFunc
	done   chan struct{}
}

func NewHub(cfg HubConfig) *Hub {
	if cfg.PollInterval <= 0 {
		cfg.PollInterval = defaultPoll
	}
	return &Hub{
		cfg:     cfg,
		seen:    make(map[string]bool),
		status:  Status{State: "connecting"},
		changed: make(chan struct{}),
	}
}

// Start запускает фоновое подключение и опрос.
func (h *Hub) Start(ctx context.Context) {
	ctx, cancel := context.WithCancel(ctx)
	h.cancel = cancel
	h.done = make(chan struct{})
	go func() {
		defer close(h.done)
		h.run(ctx)
	}()
}

// Stop останавливает опрос и закрывает подключение.
func (h *Hub) Stop() {
	if h.cancel == nil {
		return
	}
	h.cancel()
	<-h.done
}

func (h *Hub) Status() Status {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.status
}

func (h *Hub) setStatus(state string, err error) {
	st := Status{State: state}
	if err != nil {
		st.Error = err.Error()
	}
	h.mu.Lock()
	h.status = st
	h.mu.Unlock()
	if h.cfg.OnStatus != nil {
		h.cfg.OnStatus(st)
	}
}

func (h *Hub) logf(format string, args ...any) {
	if h.cfg.Logf != nil {
		h.cfg.Logf(format, args...)
	}
}

func (h *Hub) run(ctx context.Context) {
	const maxBackoff = 30 * time.Second
	backoff := 2 * time.Second
	first := true
	for {
		if first {
			h.setStatus("connecting", nil)
		}
		online, err := h.session(ctx)
		if ctx.Err() != nil {
			return
		}
		// Отказ в ключе и подобное повтор не исправит, а частые повторы
		// fail2ban сочтёт перебором: останавливаемся до перезапуска чата.
		if err != nil && h.cfg.PermanentError != nil {
			if msg := h.cfg.PermanentError(err); msg != "" {
				h.setStatus("error", errors.New(msg))
				return
			}
		}
		if online {
			backoff = 2 * time.Second
		}
		first = false
		h.setStatus("reconnecting", err)
		if !sleepCtx(ctx, backoff) {
			return
		}
		if !online {
			backoff = min(backoff*2, maxBackoff)
		}
	}
}

// session — одно подключение: подготовка каталога и опрос до обрыва.
// online сообщает, что подключение успело заработать (для сброса backoff).
func (h *Hub) session(ctx context.Context) (online bool, err error) {
	conn, err := h.cfg.Connect(ctx)
	if err != nil {
		return false, err
	}
	defer conn.Close()

	root, err := ensureLayout(conn.FS())
	if err != nil {
		return false, err
	}
	h.mu.Lock()
	h.conn, h.root = conn, root
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		h.conn = nil
		h.mu.Unlock()
	}()

	h.lastFull = time.Time{}
	if err := h.poll(conn.FS(), root); err != nil {
		return false, err
	}
	h.setStatus("online", nil)

	ticker := time.NewTicker(h.cfg.PollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return true, nil
		case <-conn.Done():
			return true, errors.New("соединение с сервером потеряно")
		case <-ticker.C:
			if err := h.poll(conn.FS(), root); err != nil {
				return true, err
			}
		}
	}
}

// ensureLayout создаёт каталоги чата и ставит или обновляет cc-chat.
func ensureLayout(fs FS) (string, error) {
	home, err := fs.Home()
	if err != nil {
		return "", fmt.Errorf("домашний каталог на сервере: %w", err)
	}
	root := path.Join(home, RootDirName)
	for _, dir := range []string{root, path.Join(root, "messages"), path.Join(root, "files")} {
		if err := fs.MkdirAll(dir); err != nil {
			return "", fmt.Errorf("создать %s: %w", dir, err)
		}
	}
	_ = fs.Chmod(root, 0o700)

	helper := path.Join(root, HelperName)
	if current, err := readAll(fs, helper, int64(len(helperScript))+1); err == nil && string(current) == string(helperScript) {
		return root, nil
	}
	// Уникальное имя: две машины могут подключиться одновременно.
	tmp := path.Join(root, "."+HelperName+"-"+rand.Text()+".tmp")
	if err := writeFile(fs, tmp, strings.NewReader(string(helperScript))); err != nil {
		return "", fmt.Errorf("установить %s: %w", HelperName, err)
	}
	if err := fs.Chmod(tmp, 0o700); err != nil {
		_ = fs.Remove(tmp)
		return "", err
	}
	if err := fs.Rename(tmp, helper); err != nil {
		_ = fs.Remove(tmp)
		return "", fmt.Errorf("установить %s: %w", HelperName, err)
	}
	return root, nil
}

func readAll(fs FS, p string, limit int64) ([]byte, error) {
	f, err := fs.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, limit))
}

func writeFile(fs FS, p string, src io.Reader) error {
	f, err := fs.CreateExcl(p)
	if err != nil {
		return err
	}
	_, err = io.Copy(f, src)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	return closeErr
}

// poll подтягивает новые файлы сообщений. ReadDir дорог на больших каталогах,
// поэтому он идёт только после смены mtime каталога. SFTP отдаёт mtime с
// точностью до секунды, так что после изменения ещё несколько циклов читаем
// каталог заново, чтобы не пропустить запись в ту же секунду.
func (h *Hub) poll(fs FS, root string) error {
	dir := path.Join(root, "messages")
	info, err := fs.Stat(dir)
	if err != nil {
		return err
	}
	mod := info.ModTime()
	full := !h.loaded || time.Since(h.lastFull) >= fullScanEvery
	switch {
	case !mod.Equal(h.lastMod):
		h.rescans = rescansOnChange
	case full:
	case h.rescans > 0:
		h.rescans--
	default:
		return nil
	}
	h.lastMod = mod
	if full {
		h.lastFull = time.Now()
	}

	entries, err := fs.ReadDir(dir)
	if err != nil {
		return err
	}
	h.mu.Lock()
	var fresh []string
	for _, e := range entries {
		if id, ok := IDFromFileName(e.Name()); ok && !h.seen[id] {
			fresh = append(fresh, id)
		}
	}
	h.mu.Unlock()
	sort.Strings(fresh)

	toRead := fresh
	if !h.loaded && len(toRead) > maxCached {
		// При первом запуске читаем только хвост истории.
		h.mu.Lock()
		for _, id := range toRead[:len(toRead)-maxCached] {
			h.seen[id] = true
		}
		h.mu.Unlock()
		toRead = toRead[len(toRead)-maxCached:]
	}

	var added []Message
	for _, id := range toRead {
		f, err := fs.Open(path.Join(dir, FileName(id)))
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return err
		}
		m, err := Parse(id, f)
		f.Close()
		if err != nil {
			h.logf("chat: skip %s: %v", id, err)
			h.mu.Lock()
			h.seen[id] = true
			h.mu.Unlock()
			continue
		}
		added = append(added, m)
	}
	h.loaded = true
	h.add(added)
	return nil
}

// add кладёт сообщения в кэш, оповещает UI и ждущих Wait.
func (h *Hub) add(msgs []Message) {
	h.mu.Lock()
	var fresh []Message
	for _, m := range msgs {
		if h.seen[m.ID] {
			continue
		}
		h.seen[m.ID] = true
		fresh = append(fresh, m)
	}
	if len(fresh) == 0 {
		h.mu.Unlock()
		return
	}
	h.msgs = append(h.msgs, fresh...)
	sort.SliceStable(h.msgs, func(i, j int) bool { return h.msgs[i].ID < h.msgs[j].ID })
	if len(h.msgs) > maxCached {
		h.msgs = append([]Message(nil), h.msgs[len(h.msgs)-maxCached:]...)
	}
	close(h.changed)
	h.changed = make(chan struct{})
	h.mu.Unlock()

	sort.SliceStable(fresh, func(i, j int) bool { return fresh[i].ID < fresh[j].ID })
	if h.cfg.OnMessages != nil {
		h.cfg.OnMessages(fresh)
	}
}

// Messages возвращает сообщения с id > after (все, если after пуст);
// limit > 0 оставляет только последние limit.
func (h *Hub) Messages(after string, limit int) []Message {
	h.mu.Lock()
	defer h.mu.Unlock()
	start := sort.Search(len(h.msgs), func(i int) bool { return h.msgs[i].ID > after })
	out := append([]Message(nil), h.msgs[start:]...)
	if limit > 0 && len(out) > limit {
		out = out[len(out)-limit:]
	}
	return out
}

// Latest — id последнего известного сообщения.
func (h *Hub) Latest() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.msgs) == 0 {
		return ""
	}
	return h.msgs[len(h.msgs)-1].ID
}

// Wait ждёт сообщений с id > after до отмены ctx.
func (h *Hub) Wait(ctx context.Context, after string) []Message {
	for {
		h.mu.Lock()
		ch := h.changed
		h.mu.Unlock()
		if msgs := h.Messages(after, 0); len(msgs) > 0 {
			return msgs
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ch:
		}
	}
}

// Find возвращает сообщение из кэша.
func (h *Hub) Find(id string) (Message, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	i := sort.Search(len(h.msgs), func(i int) bool { return h.msgs[i].ID >= id })
	if i < len(h.msgs) && h.msgs[i].ID == id {
		return h.msgs[i], true
	}
	return Message{}, false
}

func (h *Hub) current() (FS, string, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.conn == nil {
		return nil, "", ErrOffline
	}
	return h.conn.FS(), h.root, nil
}

// Send публикует текстовое сообщение. ID и время задаются здесь.
func (h *Hub) Send(m Message) (Message, error) {
	fs, root, err := h.current()
	if err != nil {
		return Message{}, err
	}
	now := time.Now()
	m.ID = NewID(now)
	m.Time = now.UTC().Format(time.RFC3339)
	m.File, m.Size = "", 0
	if err := m.Normalize(); err != nil {
		return Message{}, err
	}
	if err := publish(fs, root, m); err != nil {
		return Message{}, err
	}
	h.add([]Message{m})
	return m, nil
}

// SendFile загружает файл в files/<id>/ и публикует сообщение со ссылкой на него.
func (h *Hub) SendFile(ctx context.Context, m Message, localPath string, onProgress func(Progress)) (Message, error) {
	fs, root, err := h.current()
	if err != nil {
		return Message{}, err
	}
	src, err := os.Open(localPath)
	if err != nil {
		return Message{}, err
	}
	defer src.Close()
	st, err := src.Stat()
	if err != nil {
		return Message{}, err
	}
	if st.IsDir() {
		return Message{}, errors.New("папки отправлять нельзя, только файлы")
	}
	if st.Size() > MaxFileBytes {
		return Message{}, fmt.Errorf("файл больше %d МБ", MaxFileBytes>>20)
	}
	name, err := CleanFileName(filepath.Base(localPath))
	if err != nil {
		return Message{}, err
	}

	now := time.Now()
	m.ID = NewID(now)
	m.Time = now.UTC().Format(time.RFC3339)
	m.File, m.Size = name, st.Size()
	if err := m.Normalize(); err != nil {
		return Message{}, err
	}

	pr := newProgress(ctx, src, Progress{Key: localPath, Op: "upload", FileName: name, Total: st.Size()}, onProgress)
	dir := path.Join(root, "files", m.ID)
	err = func() error {
		if err := fs.MkdirAll(dir); err != nil {
			return err
		}
		tmp := path.Join(dir, ".upload.part")
		if err := writeFile(fs, tmp, pr); err != nil {
			_ = fs.Remove(tmp)
			return err
		}
		if err := fs.Rename(tmp, path.Join(dir, name)); err != nil {
			_ = fs.Remove(tmp)
			return err
		}
		return publish(fs, root, m)
	}()
	if err != nil {
		pr.fail(err)
		return Message{}, err
	}
	pr.finish(path.Join(dir, name))
	h.add([]Message{m})
	return m, nil
}

// Download сохраняет вложение сообщения id в localPath.
func (h *Hub) Download(ctx context.Context, id, localPath string, onProgress func(Progress)) error {
	m, ok := h.Find(id)
	if !ok || m.File == "" {
		return fmt.Errorf("в сообщении %s нет файла", id)
	}
	fs, root, err := h.current()
	if err != nil {
		return err
	}
	src, err := fs.Open(path.Join(root, "files", m.ID, m.File))
	if err != nil {
		return fmt.Errorf("файл на сервере: %w", err)
	}
	defer src.Close()

	pr := newProgress(ctx, src, Progress{Key: id, Op: "download", FileName: m.File, Total: m.Size}, onProgress)
	err = func() error {
		tmp, err := os.CreateTemp(filepath.Dir(localPath), ".crystal-chat-*.part")
		if err != nil {
			return err
		}
		_, err = io.Copy(tmp, pr)
		closeErr := tmp.Close()
		if err == nil {
			err = closeErr
		}
		if err == nil {
			err = os.Rename(tmp.Name(), localPath)
		}
		if err != nil {
			_ = os.Remove(tmp.Name())
		}
		return err
	}()
	if err != nil {
		pr.fail(err)
		return err
	}
	pr.finish(localPath)
	return nil
}

// publish пишет messages/.<id>.tmp и переименовывает его в <id>.msg:
// читатели никогда не видят недописанный файл.
func publish(fs FS, root string, m Message) error {
	data, err := Encode(m)
	if err != nil {
		return err
	}
	dir := path.Join(root, "messages")
	tmp := path.Join(dir, "."+m.ID+".tmp")
	if err := writeFile(fs, tmp, strings.NewReader(string(data))); err != nil {
		_ = fs.Remove(tmp)
		return fmt.Errorf("записать сообщение: %w", err)
	}
	if err := fs.Rename(tmp, path.Join(dir, FileName(m.ID))); err != nil {
		_ = fs.Remove(tmp)
		return fmt.Errorf("опубликовать сообщение: %w", err)
	}
	return nil
}

type progressReader struct {
	ctx      context.Context
	r        io.Reader
	p        Progress
	cb       func(Progress)
	lastEmit time.Time
}

func newProgress(ctx context.Context, r io.Reader, p Progress, cb func(Progress)) *progressReader {
	return &progressReader{ctx: ctx, r: r, p: p, cb: cb}
}

func (p *progressReader) Read(b []byte) (int, error) {
	if err := p.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := p.r.Read(b)
	if n > 0 {
		p.p.Sent += int64(n)
		pct := 100
		if p.p.Total > 0 {
			pct = int(p.p.Sent * 100 / p.p.Total)
			if pct > 100 {
				pct = 100
			}
		}
		if p.cb != nil && pct != p.p.Percent && time.Since(p.lastEmit) >= 80*time.Millisecond {
			p.p.Percent = pct
			p.lastEmit = time.Now()
			p.cb(p.p)
		}
	}
	return n, err
}

func (p *progressReader) finish(dst string) {
	if p.cb == nil {
		return
	}
	p.p.Percent, p.p.Done, p.p.Path = 100, true, dst
	p.cb(p.p)
}

func (p *progressReader) fail(err error) {
	if p.cb == nil {
		return
	}
	p.p.Done, p.p.Error = true, err.Error()
	p.cb(p.p)
}

func sleepCtx(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}
