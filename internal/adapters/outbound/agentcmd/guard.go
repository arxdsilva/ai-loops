package agentcmd

import (
	"os"
	"path/filepath"
	"strings"
)

const refusal = "loops: %s is refused in a private advisory lane (BACKLOG-ADVISORY §7)"

const gitGuard = `#!/bin/sh
real=@REAL@
refuse() { echo "loops: git $1 is refused in a private advisory lane (BACKLOG-ADVISORY §7)" >&2; exit 1; }
check() {
  while [ $# -gt 0 ]; do
    case "$1" in
      -C|-c|--git-dir|--work-tree|--namespace|--super-prefix|--config-env|--attr-source) shift; [ $# -gt 0 ] && shift ;;
      -*) shift ;;
      *) break ;;
    esac
  done
  [ $# -gt 0 ] || return 0
  sub=$1; shift
  case "$sub" in
    push|send-pack) refuse "$sub" ;;
    remote)
      while [ $# -gt 0 ]; do
        case "$1" in -*) shift ;; *) break ;; esac
      done
      case "${1:-}" in add|set-url) refuse "remote $1" ;; esac ;;
  esac
}
check "$@"
exec "$real" "$@"
`

// writeGuards writes the lane's guards into dir: gh and glab always refuse;
// git refuses what would reach a remote and runs realGit (an absolute path)
// for everything else. They are POSIX sh and exist to say why, not to be the
// barrier (BACKLOG-ADVISORY §7).
func writeGuards(dir, realGit string) error {
	for _, tool := range []string{"gh", "glab"} {
		body := "#!/bin/sh\necho '" + strings.Replace(refusal, "%s", tool, 1) + "' >&2\nexit 1\n"
		if err := os.WriteFile(filepath.Join(dir, tool), []byte(body), 0o755); err != nil {
			return err
		}
	}
	if realGit == "" {
		return nil
	}
	body := strings.Replace(gitGuard, "@REAL@", shellQuote(realGit), 1)
	return os.WriteFile(filepath.Join(dir, "git"), []byte(body), 0o755)
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }
