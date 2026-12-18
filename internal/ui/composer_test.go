//go:build ui

package ui

import (
	"strings"
	"testing"

	qt "github.com/mappu/miqt/qt6"
)

func TestShouldSendKey(t *testing.T) {
	for _, key := range []qt.Key{qt.Key_Return, qt.Key_Enter} {
		if !shouldSendKey(key, qt.NoModifier) {
			t.Errorf("key %v should send", key)
		}
		for _, modifier := range []qt.KeyboardModifier{qt.ShiftModifier, qt.ControlModifier, qt.AltModifier, qt.MetaModifier} {
			if shouldSendKey(key, modifier) {
				t.Errorf("key %v with modifier %v should not send", key, modifier)
			}
		}
	}
	if shouldSendKey(qt.Key_A, qt.NoModifier) {
		t.Fatal("ordinary key should not send")
	}
}

func TestComposerQtKeyDelivery(t *testing.T) {
	sent := 0
	composer := NewComposer(func() { sent++ })
	defer composer.Hide()
	composer.SetPlainText("hello")
	composer.Show()

	sendKey := func(key qt.Key, modifiers qt.KeyboardModifier, autoRepeat bool) {
		event := qt.NewQKeyEvent4(qt.QEvent__KeyPress, int(key), modifiers, string(rune(13)), autoRepeat)
		defer event.Delete()
		qt.QCoreApplication_SendEvent(composer.QObject, event.QEvent)
	}
	sendKey(qt.Key_Return, qt.NoModifier, false)
	if sent != 1 {
		t.Fatalf("Enter send count = %d", sent)
	}
	if got := composer.ToPlainText(); got != "hello" {
		t.Fatalf("Enter changed composer text to %q", got)
	}
	sendKey(qt.Key_Return, qt.ShiftModifier, false)
	if sent != 1 {
		t.Fatalf("Shift+Enter sent a message")
	}
	if got := composer.ToPlainText(); !strings.Contains(got, string(rune(10))) {
		t.Fatalf("Shift+Enter did not insert a newline: %q", got)
	}
	sendKey(qt.Key_Return, qt.NoModifier, true)
	if sent != 1 {
		t.Fatalf("auto-repeat sent a duplicate message")
	}
}
