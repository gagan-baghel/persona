package shellread

import (
	"strings"

	"github.com/nwverse/persona/server/internal/lazyre"
)

var bare = lazyre.New("^[A-Za-z0-9][A-Za-z0-9._+-]{0,63}$")
var sub = lazyre.New("^[A-Za-z0-9_+][A-Za-z0-9_+-]{0,63}$")

func BareName(s string) bool { return bare.MatchString(s) }

// Exclude executors and tools whose operands may be actions or writable files.
const MetaDenyList = "git op hostname sh bash zsh dash fish ksh csh tcsh env exec eval sudo su doas xargs nohup setsid chroot nsenter shutdown reboot halt poweroff kill pkill killall osascript powershell pwsh cmd source busybox timeout nice time watch ssh scp rsync rm mv cp mkdir touch tee dd chmod chown ln curl wget make npx pip pip3 bun deno vim vi emacs open start systemctl service mount umount printf echo cd export unset alias read trap exit return break continue set shift umask ulimit " +
	"rmdir unlink mkfifo mknod script sqlite3 pbcopy pbpaste sponge truncate install split csplit patch ed ex shred launchctl defaults plutil security crontab at yes xdg-open"

// Only these public command families parse help after a topic. Ordinary
// utilities can interpret every word after the first operand as another file.
const topicCommands = "gh docker kubectl go cargo personad helm terraform aws gcloud brew npm"

// Subset of topicCommands whose bare two-word "<cmd> version" subcommand is strictly read-only.
// Excludes npm (where "npm version <bump>" mutates files/git) and tools handled elsewhere.
const versionSubcommands = "go helm terraform gh cargo gcloud"

func listed(list, name string) bool { return strings.Contains(" "+list+" ", " "+name+" ") }

// MetadataQuery recognizes only complete queries with literal topic names.
func MetadataQuery(w []string) bool {
	if len(w) < 2 || len(w) > 5 || !BareName(w[0]) {
		return false
	}
	cmd := strings.ToLower(w[0])
	if listed(MetaDenyList, cmd) {
		return false
	}
	last := w[len(w)-1]
	if len(w) == 2 && (last == "--version" || last == "--help") {
		return true
	}
	return TopicHelp(w)
}

// TopicHelp is the explicit help grammar of commands with subcommands.
func TopicHelp(w []string) bool {
	if len(w) < 2 || len(w) > 5 || !listed(topicCommands, w[0]) || !BareName(w[0]) {
		return false
	}
	last := w[len(w)-1]
	if len(w) == 2 && (last == "--version" || last == "version" && listed(versionSubcommands, w[0])) {
		return true
	}
	// Some subcommands hand the remaining arguments to another executable.
	if len(w) > 2 && listed("run exec x dlx start test build apply destroy provisioner ssh scp proxy port-forward", w[1]) {
		return false
	}
	if w[1] == "help" && len(w) <= 4 {
		for _, a := range w[2:] {
			if !sub.MatchString(a) {
				return false
			}
		}
		return true
	}
	if last != "--help" && last != "-h" && !(len(w) == 2 && last == "-V") {
		return false
	}
	for _, a := range w[1 : len(w)-1] {
		if !sub.MatchString(a) {
			return false
		}
	}
	return true
}

// GitMetadata avoids topic help, which can start an external viewer.
func GitMetadata(w []string) bool {
	return len(w) == 1 && listed("--help --version version -h -v", w[0]) && !strings.Contains(w[0], " ") || len(w) == 2 && sub.MatchString(w[0]) && w[1] == "-h"
}
