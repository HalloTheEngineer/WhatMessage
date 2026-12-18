//go:build ui

package ui

import (
	"strings"

	qt "github.com/mappu/miqt/qt6"
)

// Theme contains the shared native colors used by widgets and delegates.
// QColor objects are created once and shared for the lifetime of the window.
type Theme struct {
	Dark            bool
	Window          *qt.QColor
	Sidebar         *qt.QColor
	Header          *qt.QColor
	Transcript      *qt.QColor
	Incoming        *qt.QColor
	Outgoing        *qt.QColor
	Accent          *qt.QColor
	AccentHover     *qt.QColor
	PrimaryText     *qt.QColor
	SecondaryText   *qt.QColor
	OnAccent        *qt.QColor
	Selected        *qt.QColor
	Hover           *qt.QColor
	Divider         *qt.QColor
	QuoteBackground *qt.QColor
	QuoteBar        *qt.QColor
	WallpaperDot    *qt.QColor
	DayBackground   *qt.QColor
	ReadReceipt     *qt.QColor
	Danger          *qt.QColor
	InputBackground *qt.QColor
	Border          *qt.QColor
}

// NewTheme chooses a WhatsApp-inspired palette that follows the desktop's
// light or dark window color.
func NewTheme(widget *qt.QWidget) *Theme {
	dark := false
	if widget != nil {
		window := widget.Palette().Color(qt.QPalette__Active, qt.QPalette__Window)
		dark = colorLuminance(window.Red(), window.Green(), window.Blue()) < 0.45
	}
	return NewThemeMode(dark)
}

// NewThemeMode creates an explicit palette, including for offscreen fixtures.
func NewThemeMode(dark bool) *Theme {
	if dark {
		return &Theme{
			Dark: true, Window: color("#111b21"), Sidebar: color("#111b21"),
			Header: color("#202c33"), Transcript: color("#0b141a"),
			Incoming: color("#202c33"), Outgoing: color("#005c4b"),
			Accent: color("#00a884"), AccentHover: color("#06cf9c"),
			PrimaryText: color("#e9edef"), SecondaryText: color("#8696a0"),
			OnAccent: color("#ffffff"), Selected: color("#2a3942"), Hover: color("#1f2c34"),
			Divider: color("#2a3942"), QuoteBackground: color("#17424a"), QuoteBar: color("#53bdeb"),
			WallpaperDot: qt.NewQColor11(233, 237, 239, 10), DayBackground: color("#182229"),
			ReadReceipt: color("#53bdeb"), Danger: color("#f15c6d"),
			InputBackground: color("#2a3942"), Border: color("#2a3942"),
		}
	}
	return &Theme{
		Window: color("#ffffff"), Sidebar: color("#ffffff"), Header: color("#f0f2f5"),
		Transcript: color("#efeae2"), Incoming: color("#ffffff"), Outgoing: color("#d9fdd3"),
		Accent: color("#00a884"), AccentHover: color("#008f72"),
		PrimaryText: color("#111b21"), SecondaryText: color("#667781"), OnAccent: color("#ffffff"),
		Selected: color("#d9fdd3"), Hover: color("#f5f5f5"), Divider: color("#e9edef"),
		QuoteBackground: color("#eaf3eb"), QuoteBar: color("#00a884"),
		WallpaperDot: qt.NewQColor11(17, 27, 33, 12), DayBackground: color("#f7f8fa"),
		ReadReceipt: color("#53bdeb"), Danger: color("#f15c6d"),
		InputBackground: color("#ffffff"), Border: color("#d1d7db"),
	}
}

func color(value string) *qt.QColor { return qt.NewQColor6(value) }

func setObjectName(object interface{ SetObjectName(qt.QAnyStringView) }, name string) {
	view := qt.NewQAnyStringView3(name)
	defer view.Delete()
	object.SetObjectName(*view)
}

func colorLuminance(red, green, blue int) float64 {
	return (0.2126*float64(red) + 0.7152*float64(green) + 0.0722*float64(blue)) / 255
}

// StyleSheet styles the non-delegate widgets. List rows and bubbles are
// painted natively so their geometry remains consistent at every width.
func (t *Theme) StyleSheet() string {
	replacer := strings.NewReplacer(
		"{window}", t.Window.Name(), "{sidebar}", t.Sidebar.Name(),
		"{header}", t.Header.Name(), "{transcript}", t.Transcript.Name(),
		"{accent}", t.Accent.Name(), "{accentHover}", t.AccentHover.Name(),
		"{primary}", t.PrimaryText.Name(), "{secondary}", t.SecondaryText.Name(),
		"{onAccent}", t.OnAccent.Name(), "{divider}", t.Divider.Name(),
		"{quote}", t.QuoteBackground.Name(), "{quoteBar}", t.QuoteBar.Name(),
		"{input}", t.InputBackground.Name(), "{border}", t.Border.Name(),
		"{danger}", t.Danger.Name(),
	)
	return replacer.Replace(`
QWidget#sidebar, QWidget#sidebarHeader { background-color: {sidebar}; }
QWidget#conversationPane { background-color: {transcript}; }
QWidget#conversationHeader { background-color: {header}; }
QLineEdit#searchInput, QPlainTextEdit#composer {
  background-color: {input}; color: {primary}; border: 1px solid {border};
  border-radius: 18px; padding: 8px 12px; selection-background-color: {accent};
}
QLineEdit#searchInput:focus, QPlainTextEdit#composer:focus { border: 1px solid {accent}; }
QPushButton { color: {primary}; }
QPushButton#sendButton {
  background-color: {accent}; color: {onAccent}; border: none;
  border-radius: 18px; padding: 8px 18px; font-weight: 600;
}
QPushButton#sendButton:hover { background-color: {accentHover}; }
QPushButton#sendButton:disabled { background-color: {divider}; color: {secondary}; }
QPushButton#syncButton, QPushButton#recentButton, QPushButton#olderButton {
  background: transparent; color: {secondary}; border: none; padding: 6px;
  text-align: left;
}
QPushButton#syncButton:hover, QPushButton#recentButton:hover, QPushButton#olderButton:hover { color: {accent}; }
QPushButton#cancelReplyButton { background: transparent; color: {secondary}; border: none; }
QListView { border: none; outline: none; }
QListView#chatView { background-color: {sidebar}; }
QListView#messageView { background-color: {transcript}; }
QListView::item { border: none; }
QSplitter::handle { background-color: {divider}; width: 1px; }
QLabel#headerTitle { color: {primary}; font-size: 16px; font-weight: 600; }
QLabel#headerSubtitle, QLabel#statusLabel { color: {secondary}; font-size: 12px; }
QLabel#replyBar {
  background-color: {quote}; color: {primary}; border-left: 3px solid {quoteBar};
  border-radius: 6px; padding: 8px;
}
QScrollBar:vertical { background: transparent; width: 10px; margin: 2px; }
QScrollBar::handle:vertical { background-color: {border}; border-radius: 4px; min-height: 24px; }
QScrollBar::add-line:vertical, QScrollBar::sub-line:vertical { height: 0; }
QToolTip { background-color: {header}; color: {primary}; border: 1px solid {border}; padding: 4px; }
`)
}

func deriveFont(base *qt.QFont, delta float64, bold, italic bool) (*qt.QFont, *qt.QFontMetrics) {
	var font *qt.QFont
	if base == nil {
		font = qt.NewQFont()
	} else {
		font = qt.NewQFont5(base)
	}
	if size := font.PointSizeF() + delta; size >= 8 {
		font.SetPointSizeF(size)
	} else {
		font.SetPointSizeF(8)
	}
	font.SetBold(bold)
	font.SetItalic(italic)
	return font, qt.NewQFontMetrics(font)
}
