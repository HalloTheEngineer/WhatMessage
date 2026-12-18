//go:build ui

package ui

import (
	"runtime"
	"strings"
	"time"

	qt "github.com/mappu/miqt/qt6"

	"github.com/HalloTheEngineer/WhatMessage/internal/model"
)

// ChatDelegate paints conversation and directory rows.
type ChatDelegate struct {
	*qt.QStyledItemDelegate
	model   *ChatModel
	theme   *Theme
	avatars *AvatarCache
	now     func() time.Time
}

func NewChatDelegate(model *ChatModel, theme *Theme, avatars *AvatarCache, now func() time.Time) *ChatDelegate {
	if now == nil {
		now = time.Now
	}
	delegate := &ChatDelegate{
		QStyledItemDelegate: qt.NewQStyledItemDelegate(), model: model,
		theme: theme, avatars: avatars, now: now,
	}
	delegate.OnPaint(func(_ func(*qt.QPainter, *qt.QStyleOptionViewItem, *qt.QModelIndex), painter *qt.QPainter, option *qt.QStyleOptionViewItem, index *qt.QModelIndex) {
		delegate.paint(painter, option, index)
	})
	delegate.OnSizeHint(func(_ func(*qt.QStyleOptionViewItem, *qt.QModelIndex) *qt.QSize, option *qt.QStyleOptionViewItem, index *qt.QModelIndex) *qt.QSize {
		return delegate.sizeHint(option, index)
	})
	return delegate
}

func (d *ChatDelegate) sizeHint(option *qt.QStyleOptionViewItem, _ *qt.QModelIndex) *qt.QSize {
	width := option.Rect().Width()
	if width <= 0 {
		width = 300
	}
	return qt.NewQSize2(width, 72)
}

func (d *ChatDelegate) paint(painter *qt.QPainter, option *qt.QStyleOptionViewItem, index *qt.QModelIndex) {
	chat, ok := d.model.ChatAt(index.Row())
	if !ok {
		return
	}
	painter.Save()
	defer painter.Restore()
	painter.SetRenderHint2(qt.QPainter__Antialiasing, true)
	painter.SetRenderHint2(qt.QPainter__TextAntialiasing, true)
	painter.SetRenderHint2(qt.QPainter__SmoothPixmapTransform, true)

	bounds := option.Rect()
	background := d.theme.Sidebar
	if option.State()&qt.QStyle__State_Selected != 0 {
		background = d.theme.Selected
	} else if option.State()&qt.QStyle__State_MouseOver != 0 {
		background = d.theme.Hover
	}
	painter.FillRect6(bounds, background)

	name := chat.Name
	if name == "" {
		name = chat.JID
	}
	avatarBounds := qt.NewQRect4(bounds.X()+12, bounds.Y()+12, 48, 48)
	defer avatarBounds.Delete()
	drawAvatar(painter, avatarBounds, option.Font(), chat.JID, name, d.avatars, d.theme)

	width := bounds.Width()
	textX := bounds.X() + 72
	rightX := bounds.X() + width - 12
	contentWidth := rightX - textX - 76
	if contentWidth < 24 {
		contentWidth = 24
	}
	nameBounds := qt.NewQRect4(textX, bounds.Y()+10, contentWidth, 24)
	defer nameBounds.Delete()
	nameFont, nameMetrics := deriveFont(option.Font(), 0, true, false)
	name = nameMetrics.ElidedText(name, qt.ElideRight, contentWidth)
	painter.SetFont(nameFont)
	painter.SetPen(d.theme.PrimaryText)
	painter.DrawText6(nameBounds, int(qt.AlignLeft|qt.AlignVCenter)|int(qt.TextSingleLine), name)
	nameFont.Delete()
	nameMetrics.Delete()

	smallFont, smallMetrics := deriveFont(option.Font(), -1, false, false)
	defer smallFont.Delete()
	defer smallMetrics.Delete()
	timestamp := formatChatTimestamp(chat.ActivityAt(), d.now())
	timestampBounds := qt.NewQRect4(rightX-70, bounds.Y()+10, 70, 20)
	defer timestampBounds.Delete()
	painter.SetFont(smallFont)
	painter.SetPen(d.theme.SecondaryText)
	painter.DrawText6(timestampBounds, int(qt.AlignRight|qt.AlignVCenter)|int(qt.TextSingleLine), timestamp)

	preview := chat.LastMessagePreview
	if preview == "" {
		if chat.IsConversation {
			preview = "No messages yet"
		} else {
			preview = directoryLabel(chat)
		}
	} else {
		preview = singleLine(preview)
		if chat.IsGroup && chat.LastMessageSender != "" {
			preview = chat.LastMessageSender + ": " + preview
		}
	}
	previewBounds := qt.NewQRect4(textX, bounds.Y()+38, contentWidth, 24)
	defer previewBounds.Delete()
	preview = smallMetrics.ElidedText(preview, qt.ElideRight, contentWidth)
	painter.SetFont(smallFont)
	painter.SetPen(d.theme.SecondaryText)
	painter.DrawText6(previewBounds, int(qt.AlignLeft|qt.AlignVCenter)|int(qt.TextSingleLine), preview)

	if chat.UnreadCount > 0 {
		label := "99+"
		if chat.UnreadCount < 99 {
			label = fmtInt(chat.UnreadCount)
		}
		badgeWidth := smallMetrics.HorizontalAdvance(label) + 16
		if badgeWidth < 24 {
			badgeWidth = 24
		}
		badge := qt.NewQRect4(rightX-badgeWidth, bounds.Y()+40, badgeWidth, 22)
		defer badge.Delete()
		painter.SetPenWithStyle(qt.NoPen)
		brush := qt.NewQBrush3(d.theme.Accent)
		painter.SetBrush(brush)
		painter.DrawRoundedRect3(badge, 11, 11)
		brush.Delete()
		painter.SetFont(smallFont)
		painter.SetPen(d.theme.OnAccent)
		painter.DrawText6(badge, int(qt.AlignHCenter|qt.AlignVCenter)|int(qt.TextSingleLine), label)
	} else {
		indicator := ""
		if chat.Muted(d.now()) {
			indicator = "Muted"
		}
		if chat.Pinned {
			if indicator != "" {
				indicator += " · "
			}
			indicator += "Pinned"
		}
		if indicator != "" {
			indicatorBounds := qt.NewQRect4(rightX-120, bounds.Y()+40, 120, 20)
			defer indicatorBounds.Delete()
			painter.SetFont(smallFont)
			painter.SetPen(d.theme.SecondaryText)
			painter.DrawText6(indicatorBounds, int(qt.AlignRight|qt.AlignVCenter)|int(qt.TextSingleLine), indicator)
		}
	}
}

func fmtInt(value int) string {
	if value == 0 {
		return "0"
	}
	var buffer [20]byte
	position := len(buffer)
	for value > 0 {
		position--
		buffer[position] = byte('0' + value%10)
		value /= 10
	}
	return string(buffer[position:])
}

type layoutRect struct {
	x, y, width, height int
}

func (r layoutRect) qtRect() *qt.QRect {
	return qt.NewQRect4(r.x, r.y, r.width, r.height)
}

func (l *messageLayout) translate(dx, dy int) {
	for _, rect := range []*layoutRect{&l.bubble, &l.body, &l.meta, &l.sender, &l.quote, &l.day} {
		rect.x += dx
		rect.y += dy
	}
}

type messageLayout struct {
	rowWidth, rowHeight int
	bubble              layoutRect
	body                layoutRect
	meta                layoutRect
	sender              layoutRect
	quote               layoutRect
	day                 layoutRect
	dayLabel            string
	bodyText            string
	quoteText           string
	metaText            string
}

// MessageDelegate paints day separators and left/right message bubbles.
type MessageDelegate struct {
	*qt.QStyledItemDelegate
	model *MessageModel
	theme *Theme
	now   func() time.Time
}

func NewMessageDelegate(model *MessageModel, theme *Theme, now func() time.Time) *MessageDelegate {
	if now == nil {
		now = time.Now
	}
	delegate := &MessageDelegate{QStyledItemDelegate: qt.NewQStyledItemDelegate(), model: model, theme: theme, now: now}
	delegate.OnPaint(func(_ func(*qt.QPainter, *qt.QStyleOptionViewItem, *qt.QModelIndex), painter *qt.QPainter, option *qt.QStyleOptionViewItem, index *qt.QModelIndex) {
		delegate.paint(painter, option, index)
	})
	delegate.OnSizeHint(func(_ func(*qt.QStyleOptionViewItem, *qt.QModelIndex) *qt.QSize, option *qt.QStyleOptionViewItem, index *qt.QModelIndex) *qt.QSize {
		return delegate.sizeHint(option, index)
	})
	return delegate
}

func (d *MessageDelegate) sizeHint(option *qt.QStyleOptionViewItem, index *qt.QModelIndex) *qt.QSize {
	message, previous, ok := d.messageAt(index.Row())
	if !ok {
		return qt.NewQSize2(option.Rect().Width(), 0)
	}
	layout := layoutMessage(option, message, previous, d.now())
	return qt.NewQSize2(layout.rowWidth, layout.rowHeight)
}

func (d *MessageDelegate) messageAt(row int) (model.Message, *model.Message, bool) {
	message, ok := d.model.MessageAt(row)
	if !ok {
		return model.Message{}, nil, false
	}
	if row > 0 {
		if previous, found := d.model.MessageAt(row - 1); found {
			return message, &previous, true
		}
	}
	return message, nil, true
}

func layoutMessage(option *qt.QStyleOptionViewItem, message model.Message, previous *model.Message, now time.Time) messageLayout {
	width := option.Rect().Width()
	if width <= 0 {
		width = 640
	}
	margin := 14
	if width < 420 {
		margin = 8
	}
	maxBubble := int(float64(width) * 0.76)
	if maxBubble > 580 {
		maxBubble = 580
	}
	availableWidth := width - 2*margin
	if availableWidth < 1 {
		availableWidth = 1
	}
	if maxBubble > availableWidth || maxBubble < 80 {
		maxBubble = availableWidth
	}
	padding := 12
	if maxBubble < 180 {
		padding = 8
	}
	if maxBubble <= 2*padding {
		padding = (maxBubble - 1) / 2
		if padding < 0 {
			padding = 0
		}
	}

	bodyFont, bodyMetrics := deriveFont(option.Font(), 0, false, message.Revoked)
	defer bodyFont.Delete()
	defer bodyMetrics.Delete()
	smallFont, smallMetrics := deriveFont(option.Font(), -1, false, false)
	defer smallFont.Delete()
	defer smallMetrics.Delete()

	bodyText := message.Body
	if message.Revoked {
		bodyText = "Message deleted"
	} else if strings.TrimSpace(bodyText) == "" {
		bodyText = kindLabel(message.Kind)
	}
	quoteText := singleLine(message.QuoteBody)
	if message.QuoteID != "" && quoteText == "" {
		quoteText = "Quoted message"
	}
	showSender := isGroupMessage(message) && !message.FromMe && message.SenderName != ""
	senderHeight := 0
	if showSender {
		senderHeight = 20
	}
	quoteHeight := 0
	if quoteText != "" {
		quoteHeight = 52
	}

	metaText := formatMessageTimestamp(message.Timestamp)
	if !message.EditedAt.IsZero() {
		if metaText != "" {
			metaText = "edited · " + metaText
		} else {
			metaText = "edited"
		}
	}
	if marker := statusMarker(message); marker != "" {
		metaText += " " + marker
	}
	metaWidth := smallMetrics.HorizontalAdvance(metaText)
	textWidth := maxBubble - 2*padding
	if textWidth < 1 {
		textWidth = 1
	}
	flags := int(qt.AlignLeft|qt.AlignTop) | int(qt.TextWordWrap)

	contentWidth := metaWidth
	for _, line := range strings.Split(bodyText, "\n") {
		if lineWidth := bodyMetrics.HorizontalAdvance(line); lineWidth > contentWidth {
			contentWidth = lineWidth
		}
	}
	if showSender {
		if senderWidth := bodyMetrics.HorizontalAdvance(message.SenderName); senderWidth > contentWidth {
			contentWidth = senderWidth
		}
	}
	if quoteText != "" {
		if quoteWidth := smallMetrics.HorizontalAdvance(quoteText); quoteWidth > contentWidth {
			contentWidth = quoteWidth
		}
	}
	bubbleWidth := contentWidth + 2*padding
	if bubbleWidth < 112 {
		bubbleWidth = 112
	}
	if bubbleWidth > maxBubble {
		bubbleWidth = maxBubble
	}
	textWidth = bubbleWidth - 2*padding
	if textWidth < 1 {
		textWidth = 1
	}
	bounding := bodyMetrics.BoundingRect4(0, 0, textWidth, 10000, flags, bodyText)
	bodyHeight := bounding.Height()
	// BoundingRect4 installs a finalizer; clear it before explicit deletion.
	runtime.SetFinalizer(bounding, nil)
	bounding.Delete()
	if bodyHeight < bodyMetrics.Height() {
		bodyHeight = bodyMetrics.Height()
	}

	dayHeight := 0
	dayLabel := ""
	if previous == nil || !sameLocalDay(previous.Timestamp, message.Timestamp) {
		dayHeight = 32
		dayLabel = formatDayLabel(message.Timestamp, now)
	}
	bubbleHeight := 8 + senderHeight + quoteHeight + bodyHeight + 22 + 8
	if bubbleHeight < 46 {
		bubbleHeight = 46
	}
	bubbleY := dayHeight + 4
	bubbleX := margin
	if message.FromMe {
		bubbleX = width - margin - bubbleWidth
	}
	dayWidth := width - 2*margin
	if dayWidth > 260 {
		dayWidth = 260
	}
	dayRect := layoutRect{}
	if dayLabel != "" {
		dayRect = layoutRect{x: (width - dayWidth) / 2, y: 2, width: dayWidth, height: 24}
	}
	layout := messageLayout{
		rowWidth: width, rowHeight: bubbleY + bubbleHeight + 8,
		bubble:   layoutRect{x: bubbleX, y: bubbleY, width: bubbleWidth, height: bubbleHeight},
		body:     layoutRect{x: bubbleX + padding, y: bubbleY + 8 + senderHeight + quoteHeight, width: textWidth, height: bodyHeight},
		meta:     layoutRect{x: bubbleX + padding, y: bubbleY + bubbleHeight - 24, width: bubbleWidth - 2*padding, height: 18},
		day:      dayRect,
		dayLabel: dayLabel, bodyText: bodyText, quoteText: quoteText, metaText: metaText,
	}
	if showSender {
		layout.sender = layoutRect{x: bubbleX + padding, y: bubbleY + 6, width: bubbleWidth - 2*padding, height: 18}
	}
	if quoteText != "" {
		layout.quote = layoutRect{x: bubbleX + padding, y: bubbleY + 8 + senderHeight, width: bubbleWidth - 2*padding, height: quoteHeight - 4}
	}
	return layout
}

func (d *MessageDelegate) paint(painter *qt.QPainter, option *qt.QStyleOptionViewItem, index *qt.QModelIndex) {
	message, previous, ok := d.messageAt(index.Row())
	if !ok {
		return
	}
	layout := layoutMessage(option, message, previous, d.now())
	layout.translate(option.Rect().X(), option.Rect().Y())
	painter.Save()
	defer painter.Restore()
	painter.SetRenderHint2(qt.QPainter__Antialiasing, true)
	painter.SetRenderHint2(qt.QPainter__TextAntialiasing, true)
	paintTranscriptBackground(painter, option.Rect(), d.theme)

	smallFont, smallMetrics := deriveFont(option.Font(), -1, false, false)
	defer smallFont.Delete()
	defer smallMetrics.Delete()
	if layout.dayLabel != "" {
		day := layout.day.qtRect()
		defer day.Delete()
		painter.SetPenWithStyle(qt.NoPen)
		brush := qt.NewQBrush3(d.theme.DayBackground)
		painter.SetBrush(brush)
		painter.DrawRoundedRect3(day, 12, 12)
		brush.Delete()
		painter.SetFont(smallFont)
		painter.SetPen(d.theme.SecondaryText)
		painter.DrawText6(day, int(qt.AlignHCenter|qt.AlignVCenter)|int(qt.TextSingleLine), layout.dayLabel)
	}

	bubble := layout.bubble.qtRect()
	defer bubble.Delete()
	bubbleColor := d.theme.Incoming
	if message.FromMe {
		bubbleColor = d.theme.Outgoing
	}
	painter.SetPenWithStyle(qt.NoPen)
	if option.State()&qt.QStyle__State_Selected != 0 {
		painter.SetPen(d.theme.Accent)
	}
	brush := qt.NewQBrush3(bubbleColor)
	painter.SetBrush(brush)
	painter.DrawRoundedRect3(bubble, 10, 10)
	brush.Delete()
	// A small rounded square forms a restrained bubble tail.
	tailX := layout.bubble.x - 4
	if message.FromMe {
		tailX = layout.bubble.x + layout.bubble.width - 6
	}
	tail := qt.NewQRect4(tailX, layout.bubble.y+layout.bubble.height-14, 10, 10)
	defer tail.Delete()
	brush = qt.NewQBrush3(bubbleColor)
	painter.SetBrush(brush)
	painter.SetPenWithStyle(qt.NoPen)
	painter.DrawRoundedRect3(tail, 2, 2)
	brush.Delete()

	if layout.sender.height > 0 {
		sender := layout.sender.qtRect()
		defer sender.Delete()
		senderFont, senderMetrics := deriveFont(option.Font(), -1, true, false)
		defer senderFont.Delete()
		defer senderMetrics.Delete()
		painter.SetFont(senderFont)
		painter.SetPen(senderColors[senderColorIndex(message.SenderJID)%len(senderColors)])
		painter.DrawText6(sender, int(qt.AlignLeft|qt.AlignVCenter)|int(qt.TextSingleLine), message.SenderName)
	}
	if layout.quote.height > 0 {
		quote := layout.quote.qtRect()
		defer quote.Delete()
		painter.FillRect6(quote, d.theme.QuoteBackground)
		bar := qt.NewQRect4(layout.quote.x, layout.quote.y, 3, layout.quote.height)
		defer bar.Delete()
		painter.FillRect6(bar, d.theme.QuoteBar)
		quoteTextBounds := qt.NewQRect4(layout.quote.x+8, layout.quote.y+2, layout.quote.width-12, layout.quote.height-4)
		defer quoteTextBounds.Delete()
		painter.SetFont(smallFont)
		painter.SetPen(d.theme.SecondaryText)
		painter.Save()
		painter.SetClipRectWithQRect(quoteTextBounds)
		painter.DrawText6(quoteTextBounds, int(qt.AlignLeft|qt.AlignTop)|int(qt.TextWordWrap), layout.quoteText)
		painter.Restore()
	}

	body := layout.body.qtRect()
	defer body.Delete()
	bodyFont, bodyMetrics := deriveFont(option.Font(), 0, false, message.Revoked)
	defer bodyFont.Delete()
	defer bodyMetrics.Delete()
	painter.SetFont(bodyFont)
	textColor := d.theme.PrimaryText
	if message.Revoked {
		textColor = d.theme.SecondaryText
	}
	painter.SetPen(textColor)
	painter.DrawText6(body, int(qt.AlignLeft|qt.AlignTop)|int(qt.TextWordWrap), layout.bodyText)

	meta := layout.meta.qtRect()
	defer meta.Delete()
	metaColor := d.theme.SecondaryText
	if message.Status == model.StatusRead {
		metaColor = d.theme.ReadReceipt
	} else if message.Status == model.StatusFailed {
		metaColor = d.theme.Danger
	}
	painter.SetFont(smallFont)
	painter.SetPen(metaColor)
	painter.DrawText6(meta, int(qt.AlignRight|qt.AlignVCenter)|int(qt.TextSingleLine), layout.metaText)
}

var senderColors = []*qt.QColor{
	color("#35cd96"), color("#53bdeb"), color("#c39af5"), color("#f0a35e"),
	color("#e97b8f"), color("#72a7f5"),
}

func paintTranscriptBackground(painter *qt.QPainter, bounds *qt.QRect, theme *Theme) {
	painter.FillRect6(bounds, theme.Transcript)
	painter.SetPenWithStyle(qt.NoPen)
	brush := qt.NewQBrush3(theme.WallpaperDot)
	painter.SetBrush(brush)
	row := 0
	for y := bounds.Y() + 20; y < bounds.Bottom(); y += 48 {
		offset := 0
		if row%2 == 1 {
			offset = 24
		}
		for x := bounds.X() + 20 + offset; x < bounds.X()+bounds.Width(); x += 48 {
			painter.DrawEllipse2(x, y, 3, 3)
		}
		row++
	}
	brush.Delete()
}
