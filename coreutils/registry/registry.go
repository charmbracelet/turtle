// Package registry lists the core utilities which can be bundled into a
// single multi-call binary.
package registry

import (
	"charm.land/turtle/coreutils"

	"charm.land/turtle/coreutils/programs/b2sum"
	"charm.land/turtle/coreutils/programs/base32"
	"charm.land/turtle/coreutils/programs/base64"
	"charm.land/turtle/coreutils/programs/basename"
	"charm.land/turtle/coreutils/programs/bc"
	"charm.land/turtle/coreutils/programs/cat"
	"charm.land/turtle/coreutils/programs/chgrp"
	"charm.land/turtle/coreutils/programs/chmod"
	"charm.land/turtle/coreutils/programs/chown"
	"charm.land/turtle/coreutils/programs/cksum"
	"charm.land/turtle/coreutils/programs/cmp"
	"charm.land/turtle/coreutils/programs/comm"
	"charm.land/turtle/coreutils/programs/compress"
	"charm.land/turtle/coreutils/programs/cp"
	"charm.land/turtle/coreutils/programs/csplit"
	"charm.land/turtle/coreutils/programs/cut"
	"charm.land/turtle/coreutils/programs/date"
	"charm.land/turtle/coreutils/programs/dd"
	"charm.land/turtle/coreutils/programs/diff"
	"charm.land/turtle/coreutils/programs/dirname"
	"charm.land/turtle/coreutils/programs/du"
	"charm.land/turtle/coreutils/programs/echo"
	"charm.land/turtle/coreutils/programs/env"
	"charm.land/turtle/coreutils/programs/expand"
	"charm.land/turtle/coreutils/programs/expr"
	falseprog "charm.land/turtle/coreutils/programs/false"
	"charm.land/turtle/coreutils/programs/find"
	"charm.land/turtle/coreutils/programs/fmt"
	"charm.land/turtle/coreutils/programs/fold"
	"charm.land/turtle/coreutils/programs/grep"
	"charm.land/turtle/coreutils/programs/gunzip"
	"charm.land/turtle/coreutils/programs/gzcat"
	"charm.land/turtle/coreutils/programs/gzip"
	"charm.land/turtle/coreutils/programs/head"
	"charm.land/turtle/coreutils/programs/id"
	"charm.land/turtle/coreutils/programs/install"
	"charm.land/turtle/coreutils/programs/join"
	"charm.land/turtle/coreutils/programs/link"
	"charm.land/turtle/coreutils/programs/ln"
	"charm.land/turtle/coreutils/programs/logname"
	"charm.land/turtle/coreutils/programs/look"
	"charm.land/turtle/coreutils/programs/ls"
	"charm.land/turtle/coreutils/programs/md5sum"
	"charm.land/turtle/coreutils/programs/mkdir"
	"charm.land/turtle/coreutils/programs/mktemp"
	"charm.land/turtle/coreutils/programs/mv"
	"charm.land/turtle/coreutils/programs/nice"
	"charm.land/turtle/coreutils/programs/nl"
	"charm.land/turtle/coreutils/programs/nohup"
	"charm.land/turtle/coreutils/programs/nproc"
	"charm.land/turtle/coreutils/programs/numfmt"
	"charm.land/turtle/coreutils/programs/od"
	"charm.land/turtle/coreutils/programs/paste"
	"charm.land/turtle/coreutils/programs/patch"
	"charm.land/turtle/coreutils/programs/pr"
	"charm.land/turtle/coreutils/programs/printenv"
	"charm.land/turtle/coreutils/programs/printf"
	"charm.land/turtle/coreutils/programs/pwd"
	"charm.land/turtle/coreutils/programs/readlink"
	"charm.land/turtle/coreutils/programs/realpath"
	"charm.land/turtle/coreutils/programs/rm"
	"charm.land/turtle/coreutils/programs/rmdir"
	"charm.land/turtle/coreutils/programs/sed"
	"charm.land/turtle/coreutils/programs/seq"
	"charm.land/turtle/coreutils/programs/sha1sum"
	"charm.land/turtle/coreutils/programs/sha224sum"
	"charm.land/turtle/coreutils/programs/sha256sum"
	"charm.land/turtle/coreutils/programs/sha384sum"
	"charm.land/turtle/coreutils/programs/sha512sum"
	"charm.land/turtle/coreutils/programs/shasum"
	"charm.land/turtle/coreutils/programs/shuf"
	"charm.land/turtle/coreutils/programs/sleep"
	"charm.land/turtle/coreutils/programs/sort"
	"charm.land/turtle/coreutils/programs/split"
	"charm.land/turtle/coreutils/programs/stat"
	"charm.land/turtle/coreutils/programs/strings"
	"charm.land/turtle/coreutils/programs/sum"
	"charm.land/turtle/coreutils/programs/sync"
	"charm.land/turtle/coreutils/programs/tac"
	"charm.land/turtle/coreutils/programs/tail"
	"charm.land/turtle/coreutils/programs/tar"
	"charm.land/turtle/coreutils/programs/tee"
	"charm.land/turtle/coreutils/programs/test"
	"charm.land/turtle/coreutils/programs/time"
	"charm.land/turtle/coreutils/programs/timeout"
	"charm.land/turtle/coreutils/programs/touch"
	"charm.land/turtle/coreutils/programs/tr"
	trueprog "charm.land/turtle/coreutils/programs/true"
	"charm.land/turtle/coreutils/programs/truncate"
	"charm.land/turtle/coreutils/programs/tsort"
	"charm.land/turtle/coreutils/programs/tty"
	"charm.land/turtle/coreutils/programs/uname"
	"charm.land/turtle/coreutils/programs/uncompress"
	"charm.land/turtle/coreutils/programs/unexpand"
	"charm.land/turtle/coreutils/programs/uniq"
	"charm.land/turtle/coreutils/programs/unlink"
	"charm.land/turtle/coreutils/programs/unzip"
	"charm.land/turtle/coreutils/programs/uudecode"
	"charm.land/turtle/coreutils/programs/uuencode"
	"charm.land/turtle/coreutils/programs/wc"
	"charm.land/turtle/coreutils/programs/which"
	"charm.land/turtle/coreutils/programs/whoami"
	"charm.land/turtle/coreutils/programs/xargs"
	"charm.land/turtle/coreutils/programs/yes"
	"charm.land/turtle/coreutils/programs/zcat"
	"charm.land/turtle/coreutils/programs/zip"
)

// All returns the utilities that can be bundled, mapped from their names.
// The map is rebuilt on every call, so callers are free to change their own
// copy.
func All() map[string]coreutils.NewFunc {
	return map[string]coreutils.NewFunc{
		"b2sum":      b2sum.New,
		"base32":     base32.New,
		"base64":     base64.New,
		"basename":   basename.New,
		"bc":         bc.New,
		"cat":        cat.New,
		"chgrp":      chgrp.New,
		"chmod":      chmod.New,
		"chown":      chown.New,
		"cksum":      cksum.New,
		"cmp":        cmp.New,
		"comm":       comm.New,
		"compress":   compress.New,
		"cp":         cp.New,
		"csplit":     csplit.New,
		"cut":        cut.New,
		"date":       date.New,
		"dd":         dd.New,
		"diff":       diff.New,
		"dirname":    dirname.New,
		"du":         du.New,
		"echo":       echo.New,
		"env":        env.New,
		"expand":     expand.New,
		"expr":       expr.New,
		"false":      falseprog.New,
		"find":       find.New,
		"fmt":        fmt.New,
		"fold":       fold.New,
		"grep":       grep.New,
		"gunzip":     gunzip.New,
		"gzcat":      gzcat.New,
		"gzip":       gzip.New,
		"head":       head.New,
		"id":         id.New,
		"install":    install.New,
		"join":       join.New,
		"link":       link.New,
		"ln":         ln.New,
		"logname":    logname.New,
		"look":       look.New,
		"ls":         ls.New,
		"md5sum":     md5sum.New,
		"mkdir":      mkdir.New,
		"mktemp":     mktemp.New,
		"mv":         mv.New,
		"nice":       nice.New,
		"nl":         nl.New,
		"nohup":      nohup.New,
		"nproc":      nproc.New,
		"numfmt":     numfmt.New,
		"od":         od.New,
		"paste":      paste.New,
		"patch":      patch.New,
		"pr":         pr.New,
		"printenv":   printenv.New,
		"printf":     printf.New,
		"pwd":        pwd.New,
		"readlink":   readlink.New,
		"realpath":   realpath.New,
		"rm":         rm.New,
		"rmdir":      rmdir.New,
		"sed":        sed.New,
		"seq":        seq.New,
		"sha1sum":    sha1sum.New,
		"sha224sum":  sha224sum.New,
		"sha256sum":  sha256sum.New,
		"sha384sum":  sha384sum.New,
		"sha512sum":  sha512sum.New,
		"shasum":     shasum.New,
		"shuf":       shuf.New,
		"sleep":      sleep.New,
		"sort":       sort.New,
		"split":      split.New,
		"stat":       stat.New,
		"strings":    strings.New,
		"sum":        sum.New,
		"sync":       sync.New,
		"tac":        tac.New,
		"tail":       tail.New,
		"tar":        tar.New,
		"tee":        tee.New,
		"test":       test.New,
		"time":       time.New,
		"timeout":    timeout.New,
		"touch":      touch.New,
		"tr":         tr.New,
		"true":       trueprog.New,
		"truncate":   truncate.New,
		"tsort":      tsort.New,
		"tty":        tty.New,
		"uname":      uname.New,
		"uncompress": uncompress.New,
		"unexpand":   unexpand.New,
		"uniq":       uniq.New,
		"unlink":     unlink.New,
		"unzip":      unzip.New,
		"uudecode":   uudecode.New,
		"uuencode":   uuencode.New,
		"wc":         wc.New,
		"which":      which.New,
		"whoami":     whoami.New,
		"xargs":      xargs.New,
		"yes":        yes.New,
		"zcat":       zcat.New,
		"zip":        zip.New,
	}
}
