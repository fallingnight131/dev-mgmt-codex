// Package plugins embeds the reviewed skill and manifest into every CLI.
// The installed plugin does not depend on the source checkout.
package plugins

import "embed"

//go:embed dev-mgmt/plugin.json dev-mgmt/skills
var Files embed.FS
