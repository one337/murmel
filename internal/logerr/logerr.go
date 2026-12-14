// Package logerr describes errors about files and links of the user for
// the log, without naming them: what a user picked, wrote or pasted stays
// out of the log, which people attach to bug reports. Errors about
// Murmel's own files are logged as they are, with their paths.
package logerr

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
)

// Cause is what went wrong in err. The errors of package os and of GLib
// name the file (or the address); of them only the kind is left.
func Cause(err error) string {
	var (
		path *fs.PathError
		link *os.LinkError
		glib interface { // gotk4's gerror.GError; this package does not need GTK
			error
			Quark() uint32
			ErrorCode() int
		}
	)
	switch {
	case err == nil:
		return ""
	case errors.As(err, &path):
		return path.Op + ": " + path.Err.Error()
	case errors.As(err, &link):
		return link.Op + ": " + link.Err.Error()
	case errors.As(err, &glib):
		return fmt.Sprintf("GLib error, code %d", glib.ErrorCode())
	}
	return err.Error()
}
