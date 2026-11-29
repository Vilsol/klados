//go:build linux && !headless

package cmd

/*
#cgo pkg-config: gtk+-3.0
#define _GNU_SOURCE
#include <dlfcn.h>
#include <stdlib.h>
#include <gtk/gtk.h>

// Asks GIO's own default schema source, so the answer matches what GTK will
// see; a missing schema is reported instead of aborting like g_settings_new.
static int klados_has_schema(const char *id) {
	GSettingsSchemaSource *src = g_settings_schema_source_get_default();
	if (src == NULL) return 0;
	GSettingsSchema *schema = g_settings_schema_source_lookup(src, id, TRUE);
	if (schema == NULL) return 0;
	g_settings_schema_unref(schema);
	return 1;
}

static const char *klados_gtk_library(void) {
	Dl_info info;
	if (dladdr((void *)gtk_init, &info) && info.dli_fname) return info.dli_fname;
	return NULL;
}

static char *klados_save_dialog(const char *title, const char *name) {
	GtkWidget *dialog = gtk_file_chooser_dialog_new(title, NULL, GTK_FILE_CHOOSER_ACTION_SAVE,
		"_Cancel", GTK_RESPONSE_CANCEL, "_Save", GTK_RESPONSE_ACCEPT, NULL);
	GtkFileChooser *chooser = GTK_FILE_CHOOSER(dialog);
	gtk_file_chooser_set_do_overwrite_confirmation(chooser, TRUE);
	gtk_file_chooser_set_create_folders(chooser, TRUE);
	gtk_file_chooser_set_current_name(chooser, name);
	char *path = NULL;
	if (gtk_dialog_run(GTK_DIALOG(dialog)) == GTK_RESPONSE_ACCEPT) path = gtk_file_chooser_get_filename(chooser);
	gtk_widget_destroy(dialog);
	return path;
}
*/
import "C"

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"unsafe"

	"github.com/Vilsol/slox"
	"github.com/wailsapp/wails/v3/pkg/application"
)

const fileChooserSchema = "org.gtk.Settings.FileChooser"

func hasGSettingsSchema(id string) bool {
	cID := C.CString(id)
	defer C.free(unsafe.Pointer(cID))
	return C.klados_has_schema(cID) == 1
}

var gtkChooserOnce = sync.OnceValue(func() bool { return hasGSettingsSchema(fileChooserSchema) })

// gtkFileChooserUsable reports whether GTK can open a file chooser. GTK
// aborts the whole process when the chooser's GSettings schema is missing,
// which happens when a binary is launched outside a wrapped environment.
func gtkFileChooserUsable(ctx context.Context) bool {
	usable := gtkChooserOnce()
	if !usable {
		warnMissingSchema.Do(func() {
			slox.Warn(ctx, "GTK file dialogs disabled: GSettings schema "+fileChooserSchema+" is not installed and GTK would abort the app; using the desktop portal or the downloads folder instead",
				"fix", schemaFixHint())
		})
	}
	return usable
}

var warnMissingSchema sync.Once

func schemaFixHint() string {
	if dir := gtkSchemaDataDir(); dir != "" {
		return "launch with XDG_DATA_DIRS=" + dir + ":$XDG_DATA_DIRS"
	}
	return "run the Nix package or `nix develop`, or add GTK's gsettings-schemas directory to XDG_DATA_DIRS"
}

// gtkSchemaDataDir finds the data directory holding the schemas of the GTK
// this process loaded, as an XDG_DATA_DIRS entry; "" if there is none.
func gtkSchemaDataDir() string {
	lib := C.klados_gtk_library()
	if lib == nil {
		return ""
	}
	prefix := filepath.Dir(filepath.Dir(C.GoString(lib)))
	for _, pattern := range []string{"share/gsettings-schemas/*", "share"} {
		matches, _ := filepath.Glob(filepath.Join(prefix, pattern))
		for _, dir := range matches {
			if _, err := os.Stat(filepath.Join(dir, "glib-2.0", "schemas", "gschemas.compiled")); err == nil {
				return dir
			}
		}
	}
	return ""
}

// nativeSaveFile is GTK's save chooser with overwrite confirmation, which the
// Wails dialog does not turn on.
func (d *wailsDesktop) nativeSaveFile(title, suggestedName string) (string, error) {
	return application.InvokeSyncWithResult(func() string {
		cTitle, cName := C.CString(title), C.CString(suggestedName)
		defer C.free(unsafe.Pointer(cTitle))
		defer C.free(unsafe.Pointer(cName))
		path := C.klados_save_dialog(cTitle, cName)
		if path == nil {
			return ""
		}
		defer C.g_free(C.gpointer(path))
		return C.GoString(path)
	}), nil
}
