package official

import (
	"bytes"
	"embed"
	"fmt"
	"io/fs"
	"path"
	"strings"

	"github.com/ProtonMail/go-crypto/openpgp"
)

// keys are the OpenPGP keys of the people who sign Node's releases, one file per key named by its fingerprint: the
// keys of https://github.com/nodejs/release-keys, which are those listed under "Release keys" in Node's README (the
// current releasers and those who signed earlier releases of the allowed range). After a new releaser joins, their
// releases fail with "verification" until the key is added here.
//
//go:embed keys/*.asc
var keys embed.FS

// ReleaseKeys are the pinned keys. A file whose key does not have the fingerprint it is named by is an error.
func ReleaseKeys() (openpgp.EntityList, error) {
	files, err := fs.Glob(keys, "keys/*.asc")
	if err != nil || len(files) == 0 {
		return nil, fmt.Errorf("no pinned Node release keys: %w", err)
	}
	var out openpgp.EntityList
	for _, f := range files {
		b, err := keys.ReadFile(f)
		if err != nil {
			return nil, err
		}
		el, err := openpgp.ReadArmoredKeyRing(bytes.NewReader(b))
		if err != nil {
			return nil, fmt.Errorf("pinned key %s: %w", f, err)
		}
		want := strings.TrimSuffix(path.Base(f), ".asc")
		if len(el) != 1 || fmt.Sprintf("%X", el[0].PrimaryKey.Fingerprint) != want {
			return nil, fmt.Errorf("pinned key %s is not the key with that fingerprint", f)
		}
		out = append(out, el...)
	}
	return out, nil
}
