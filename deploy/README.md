# Deploy the playground to quill.dfg.rocks

The same shape as the game engine's deploy: push to a bare repo, a `post-receive` hook checks
the pushed commit out and builds it, and the built site is published where the web server
already looks. No docker.

One difference from the game engine, forced by this host. The checkout lives in
`~/build/quill`, in a home directory that is `drwx------`, so the web server cannot traverse
it and could never serve from there. The built site is therefore copied into `/srv/www/quill`,
where every other site on this box already lives. `DEPLOY_DIR` is the checkout,
`PUBLISH_DIR` is what Caddy reads.

## Prerequisites on the VPS

None, if these are already true:

```sh
go env GOTOOLCHAIN     # 'auto' lets an older Go fetch the version go.mod asks for
go version             # 1.21 or newer for GOTOOLCHAIN to work; go.mod requires 1.27
command -v bun curl caddy
```

`playground/src/compiler/build.ts` runs `go build -o <tmp> ./cmd/quill-wasm` on every Vite
build, so the build compiles the WebAssembly compiler from Go source and needs `go` on the
hook's `PATH`. The hook exports it itself. The build also copies `runtime/js` into
`playground/dist/quill-runtime/`, so the published site is self-contained.

## Set up the bare repo, once

Run in the account that will receive the push:

```sh
mkdir -p ~/build
git init --bare ~/build/quill.git
git --git-dir=~/build/quill.git symbolic-ref HEAD refs/heads/main
printf 'DEPLOY_DIR=/home/dan/build/quill\nPUBLISH_DIR=/srv/www/quill\n' > ~/build/quill.git/deploy.conf
cp deploy/post-receive ~/build/quill.git/hooks/post-receive
chmod +x ~/build/quill.git/hooks/post-receive
```

The hook clones itself into `DEPLOY_DIR` on the first push. `/srv/www/quill` sits beside the
five other static sites there, and the deploy sets the directories it creates to mode 755 so
the web server's user can read them.

## Add the site to Caddy

The playground gets its own file. The main `Caddyfile` serves twelve sites already, so it
gains one `import` line and nothing else.

```sh
sudo tee /etc/caddy/quill.dfg.rocks.caddy >/dev/null <<'EOF'
quill.dfg.rocks {
	root /srv/www/quill/current
	file_server
}
EOF

sudo cp /etc/caddy/Caddyfile /etc/caddy/Caddyfile.pre-quill
printf '\nimport quill.dfg.rocks.caddy\n' | sudo tee -a /etc/caddy/Caddyfile
sudo caddy validate --config /etc/caddy/Caddyfile --adapter caddyfile && sudo systemctl reload caddy
```

Validate before reloading. If validation fails the `&&` stops, the reload does not run, and
the other sites keep serving. To undo:

```sh
sudo cp /etc/caddy/Caddyfile.pre-quill /etc/caddy/Caddyfile && sudo systemctl reload caddy
```

The DNS A record for `quill.dfg.rocks` must point at this VPS before the first push, or the
deploy's health check will fail three times and roll back.

## Push

From the dev machine:

```sh
git remote add vps <user>@<host>
git push vps main:main      # the first push, which creates the remote main
git push vps develop:main   # after that, when main is meant to move
```

Only `refs/heads/main` deploys; any other ref prints one line saying it does not. Git ignores
a `post-receive` exit status, so a failed deploy still ends the push with exit 0. Read the
last lines of the push output.

## What a successful deploy prints

```
Health check proved revision <sha> is being served.
```

That line is a real claim, not "the server answered". The check requires the served bytes to
be identical to the new release's `index.html`, every `/assets/` path it references to exist
in that release, and at least one of them to be absent from the previous index. Vite's hashed
asset names are what make "this is the new build" decidable.

A failed build changes nothing: the build runs before anything is swapped. A health check
that fails three times restores the previous symlink and prints why.

Releases are kept under `/srv/www/quill/releases/<sha>`, the newest five.

## Running it by hand

From a checkout on the VPS:

```sh
DEPLOY_DIR=/home/dan/build/quill PUBLISH_DIR=/srv/www/quill ./deploy/deploy.sh
```

To exercise the build and the swap without a live site, point the health check at a local
file: `DEPLOY_HEALTH_URL=file:///srv/www/quill/current/index.html`. `DEPLOY_DRY_RUN=1` prints what
it would do and stops.