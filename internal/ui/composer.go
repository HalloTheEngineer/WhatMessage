//go:build ui

package ui

import qt "github.com/mappu/miqt/qt6"

// Composer sends on Enter and preserves Shift+Enter for multiline messages.
type Composer struct {
	*qt.QPlainTextEdit
	onSend func()
}

func NewComposer(onSend func()) *Composer {
	composer := &Composer{QPlainTextEdit: qt.NewQPlainTextEdit2(), onSend: onSend}
	composer.OnKeyPressEvent(func(super func(*qt.QKeyEvent), event *qt.QKeyEvent) {
		if shouldSendKey(qt.Key(event.Key()), event.Modifiers()) {
			if !event.IsAutoRepeat() && composer.onSend != nil {
				composer.onSend()
			}
			return
		}
		super(event)
	})
	return composer
}

func shouldSendKey(key qt.Key, modifiers qt.KeyboardModifier) bool {
	if key != qt.Key_Return && key != qt.Key_Enter {
		return false
	}
	const ignored = qt.ShiftModifier | qt.ControlModifier | qt.AltModifier | qt.MetaModifier
	return modifiers&ignored == 0
}
