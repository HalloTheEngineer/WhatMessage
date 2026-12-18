//go:build ui

package ui

import (
	"os"
	"testing"

	qt "github.com/mappu/miqt/qt6"
)

func TestMain(m *testing.M) {
	_ = os.Setenv("QT_QPA_PLATFORM", "offscreen")
	app := qt.NewQApplication([]string{"whatmessage-ui-tests"})
	_ = app
	os.Exit(m.Run())
}
