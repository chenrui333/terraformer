// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"crypto/rand"
	"os"
	"path/filepath"
)

const deleteOnClose = 0x04000000 // FILE_FLAG_DELETE_ON_CLOSE

// openHeldFile lets Windows delete the file with its last handle, even if the
// process is killed. The temporary folder belongs to the user.
func openHeldFile(dir string) (*os.File, error) {
	return os.OpenFile(filepath.Join(dir, "terraformer-strict-"+rand.Text()), os.O_RDWR|os.O_CREATE|os.O_EXCL|deleteOnClose, 0o600)
}
