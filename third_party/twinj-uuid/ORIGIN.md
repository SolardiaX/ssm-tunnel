# github.com/twinj/uuid

The session-manager-plugin source compiled into ssmt imports `github.com/twinj/uuid`, whose repository no
longer exists. This is the copy the plugin vendors at the pinned commit
(`vendor/src/github.com/twinj/uuid`, tests left out), unchanged, under its own license (`LICENSE`). go.mod points
the import here with a `replace` directive, so builds never depend on the deleted repository.
