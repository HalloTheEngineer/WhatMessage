//go:build ui

package ui

import (
	"context"
	"runtime"
	"strings"
	"sync"
	"time"

	qt "github.com/mappu/miqt/qt6"
	"github.com/mappu/miqt/qt6/mainthread"

	"github.com/HalloTheEngineer/WhatMessage/internal/ipc"
	"github.com/HalloTheEngineer/WhatMessage/internal/model"
)

const (
	avatarRequestTimeout    = 15 * time.Second
	avatarFailureTTL        = 2 * time.Minute
	maxCachedAvatars        = 128
	maxCachedAvatarFailures = 256
)

// deletePixmap clears miqt's value finalizer before explicit Qt-thread deletion.
func deletePixmap(pixmap *qt.QPixmap) {
	if pixmap == nil {
		return
	}
	runtime.SetFinalizer(pixmap, nil)
	pixmap.Delete()
}

type avatarClient interface {
	Avatar(ctx context.Context, jid string) ([]byte, string, error)
}

// AvatarCache owns UI pixmaps. Requests are scheduled by the app, never by a
// delegate's paint callback. Pixmaps are created and destroyed on the Qt thread.
type AvatarCache struct {
	client avatarClient
	start  func(func())
	ctx    context.Context
	cancel context.CancelFunc

	mu       sync.RWMutex
	images   map[string]*qt.QPixmap
	pending  map[string]bool
	failed   map[string]time.Time
	onChange func()
	closed   bool
	wg       sync.WaitGroup
}

func NewAvatarCache(client *ipc.Client) *AvatarCache {
	var source avatarClient
	if client != nil {
		source = client
	}
	return newAvatarCache(source)
}

func newAvatarCache(client avatarClient) *AvatarCache {
	ctx, cancel := context.WithCancel(context.Background())
	return &AvatarCache{
		client: client, start: mainthread.Start, ctx: ctx, cancel: cancel,
		images: make(map[string]*qt.QPixmap), pending: make(map[string]bool),
		failed: make(map[string]time.Time),
	}
}

func (c *AvatarCache) SetOnChange(callback func()) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.onChange = callback
}

func (c *AvatarCache) Get(jid string) *qt.QPixmap {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.images[jid]
}

// setFixtureImage installs an offline image on the Qt thread for smoke tests.
func (c *AvatarCache) setFixtureImage(jid string, data []byte) {
	pixmap := decodeAvatar(data)
	if pixmap == nil {
		return
	}
	c.mu.Lock()
	old := c.images[jid]
	c.images[jid] = pixmap
	c.mu.Unlock()
	if old != nil {
		deletePixmap(old)
	}
}

// Prefetch schedules only the identifiers supplied by the visible-row
// scheduler. Repeated failures are cooled down to avoid request loops.
func (c *AvatarCache) Prefetch(jids []string) {
	if c == nil || c.client == nil {
		return
	}
	for _, jid := range jids {
		jid = strings.TrimSpace(jid)
		if jid == "" {
			continue
		}
		c.mu.Lock()
		if c.closed {
			c.mu.Unlock()
			return
		}
		_, loaded := c.images[jid]
		pending := c.pending[jid]
		failedAt := c.failed[jid]
		if loaded || pending || (!failedAt.IsZero() && time.Since(failedAt) < avatarFailureTTL) {
			c.mu.Unlock()
			continue
		}
		c.pending[jid] = true
		c.wg.Add(1)
		c.mu.Unlock()
		go func(jid string) {
			defer c.wg.Done()
			c.fetch(jid)
		}(jid)
	}
}

func (c *AvatarCache) fetch(jid string) {
	if c.ctx.Err() != nil {
		return
	}
	ctx, cancel := context.WithTimeout(c.ctx, avatarRequestTimeout)
	defer cancel()
	data, _, err := c.client.Avatar(ctx, jid)
	c.start(func() {
		if c.ctx.Err() != nil {
			return
		}
		var pixmap *qt.QPixmap
		if err == nil {
			pixmap = decodeAvatar(data)
			if pixmap == nil {
				err = ipc.ErrAvatarNotFound
			}
		}

		c.mu.Lock()
		delete(c.pending, jid)
		if err != nil || pixmap == nil {
			c.failed[jid] = time.Now()
			if len(c.failed) > maxCachedAvatarFailures {
				var oldestJID string
				var oldest time.Time
				for key, failedAt := range c.failed {
					if oldestJID == "" || failedAt.Before(oldest) {
						oldestJID, oldest = key, failedAt
					}
				}
				delete(c.failed, oldestJID)
			}
			c.mu.Unlock()
			return
		}
		delete(c.failed, jid)
		old := c.images[jid]
		var evicted *qt.QPixmap
		if old == nil && len(c.images) >= maxCachedAvatars {
			for key, candidate := range c.images {
				evicted = candidate
				delete(c.images, key)
				break
			}
		}
		c.images[jid] = pixmap
		callback := c.onChange
		c.mu.Unlock()
		if old != nil {
			deletePixmap(old)
		}
		if evicted != nil {
			deletePixmap(evicted)
		}
		if callback != nil {
			callback()
		}
	})
}

// decodeAvatar creates and scales a pixmap on the Qt thread.
func decodeAvatar(data []byte) *qt.QPixmap {
	pixmap := qt.NewQPixmap()
	if !pixmap.LoadFromDataWithData(data) {
		deletePixmap(pixmap)
		return nil
	}
	scaled := pixmap.Scaled3(128, 128, qt.KeepAspectRatioByExpanding, qt.SmoothTransformation)
	deletePixmap(pixmap)
	if scaled == nil || scaled.IsNull() {
		if scaled != nil {
			deletePixmap(scaled)
		}
		return nil
	}
	return scaled
}

func (c *AvatarCache) Close() {
	if c == nil {
		return
	}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	c.closed = true
	c.mu.Unlock()
	if c.cancel != nil {
		c.cancel()
	}
	c.wg.Wait()
}

// showChatHeader updates all selected-chat identity widgets together.
// It must be called on the Qt thread.
func (a *App) showChatHeader(chat model.Chat) {
	name := chat.Name
	if name == "" {
		name = chat.JID
	}
	a.header.SetText(name)
	a.headerSubtitle.SetText(chatSubtitle(chat, a.now()))
	a.headerAvatar.SetChat(chat.JID, name)
	a.avatars.Prefetch([]string{chat.JID})
}

// scheduleVisibleAvatars limits profile requests to visible sidebar rows and
// the selected header. It runs on the Qt thread from model/scroll/resize signals.
func (a *App) scheduleVisibleAvatars() {
	if a.chatView == nil || a.chatModel == nil || a.avatars == nil {
		return
	}
	viewport := a.chatView.Viewport()
	bounds := viewport.Rect()
	if bounds.Width() <= 0 || bounds.Height() <= 0 {
		return
	}
	point := qt.NewQPoint2(bounds.Width()/2, 0)
	defer point.Delete()
	top := a.chatView.IndexAt(point)
	firstRow := 0
	if top.IsValid() {
		firstRow = top.Row()
	}
	rowCount := a.chatModel.RowCount()
	jids := make([]string, 0, 24)
	seen := make(map[string]bool)
	for row := firstRow; row < rowCount && row < firstRow+64; row++ {
		index := a.chatModel.IndexForRow(row)
		rect := a.chatView.VisualRect(index)
		if rect.Top() > bounds.Bottom() {
			break
		}
		if rect.Intersects(bounds) {
			if chat, ok := a.chatModel.ChatAt(row); ok && chat.JID != "" && !seen[chat.JID] {
				seen[chat.JID] = true
				jids = append(jids, chat.JID)
			}
		}
	}
	a.mu.Lock()
	selected := a.selected
	a.mu.Unlock()
	if selected != "" && !seen[selected] {
		jids = append(jids, selected)
	}
	a.avatars.Prefetch(jids)
}

var avatarColors = []*qt.QColor{
	color("#df8e77"), color("#7e9ccf"), color("#9a7fb8"), color("#5fa8a0"),
	color("#c98b5e"), color("#7d9b76"), color("#b47e9b"), color("#6f8faf"),
}

// AvatarWidget paints the selected chat's photo or initials in the header.
type AvatarWidget struct {
	*qt.QWidget
	theme   *Theme
	avatars *AvatarCache
	jid     string
	name    string
}

func NewAvatarWidget(theme *Theme, avatars *AvatarCache) *AvatarWidget {
	widget := &AvatarWidget{QWidget: qt.NewQWidget2(), theme: theme, avatars: avatars}
	widget.SetMinimumSize2(40, 40)
	widget.SetMaximumSize2(40, 40)
	widget.OnPaintEvent(func(super func(*qt.QPaintEvent), event *qt.QPaintEvent) {
		super(event)
		widget.paint()
	})
	return widget
}

func (w *AvatarWidget) SetChat(jid, name string) {
	w.jid = jid
	w.name = name
	w.Update()
}

func (w *AvatarWidget) paint() {
	painter := qt.NewQPainter2(w.QPaintDevice)
	defer painter.Delete()
	painter.SetRenderHint2(qt.QPainter__Antialiasing, true)
	painter.SetRenderHint2(qt.QPainter__SmoothPixmapTransform, true)
	drawAvatar(painter, w.Rect(), w.Font(), w.jid, w.name, w.avatars, w.theme)
}

func drawAvatar(painter *qt.QPainter, bounds *qt.QRect, baseFont *qt.QFont, jid, name string, avatars *AvatarCache, theme *Theme) {
	side := bounds.Width()
	if bounds.Height() < side {
		side = bounds.Height()
	}
	if side <= 0 {
		return
	}
	x := bounds.X() + (bounds.Width()-side)/2
	y := bounds.Y() + (bounds.Height()-side)/2
	target := qt.NewQRect4(x, y, side, side)
	defer target.Delete()

	if avatars != nil {
		if pixmap := avatars.Get(jid); pixmap != nil {
			path := qt.NewQPainterPath()
			defer path.Delete()
			path.AddEllipse2(float64(x), float64(y), float64(side), float64(side))
			painter.Save()
			defer painter.Restore()
			painter.SetClipPath(path)
			painter.DrawPixmap10(target, pixmap)
			return
		}
	}

	painter.Save()
	defer painter.Restore()
	painter.SetPenWithStyle(qt.NoPen)
	brush := qt.NewQBrush3(avatarColors[avatarColorIndex(jid)%len(avatarColors)])
	painter.SetBrush(brush)
	painter.DrawEllipse2(x, y, side, side)
	brush.Delete()
	font, metrics := deriveFont(baseFont, 1, true, false)
	defer font.Delete()
	defer metrics.Delete()
	painter.SetFont(font)
	painter.SetPen(theme.OnAccent)
	flags := int(qt.AlignHCenter|qt.AlignVCenter) | int(qt.TextSingleLine)
	painter.DrawText6(target, flags, initials(name))
}
