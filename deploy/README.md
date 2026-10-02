# Deploy the playground to quill.dfg.rocks

This guide sets up a Debian or Ubuntu x86-64 VPS. Point the domain's DNS A record at the VPS first, and allow inbound ports 80 and 443. Caddy uses those ports to obtain and renew HTTPS certificates.

The bare Git repository receives pushes to `main`. Its `post-receive` hook checks out the pushed commit and runs `deploy/deploy.sh`. The build runs on the VPS and needs Go 1.27.1 or newer and Bun. Vite builds the WebAssembly compiler from Go source and copies `runtime/js` into `playground/dist/quill-runtime/`, so the served release contains the full site.

## Copy the setup files

From the repository checkout on your workstation, copy the hook and Caddyfile to the VPS:

```sh
scp deploy/post-receive deploy/Caddyfile deployer@your-vps:/tmp/
```

Replace `deployer@your-vps` with the SSH account and host. Run the remaining commands on the VPS as that account. Use `sudo` where shown.

## Install Go, Bun, and Caddy

Install the Go 1.27.1 Linux x86-64 archive and verify its published checksum:

```sh
sudo apt-get update
sudo apt-get install -y ca-certificates curl git unzip
curl -fsSLo /tmp/go1.27.1.linux-amd64.tar.gz https://go.dev/dl/go1.27.1.linux-amd64.tar.gz
printf '%s  %s\n' '63d339f0da5ab53635a56f2490a7984dfe12dfcff22ad749f63edaf590168445' /tmp/go1.27.1.linux-amd64.tar.gz | sha256sum --check
sudo rm -rf /usr/local/go
sudo tar -C /usr/local -xzf /tmp/go1.27.1.linux-amd64.tar.gz
curl -fsSL https://bun.sh/install | bash
printf '\nexport PATH="$HOME/.bun/bin:/usr/local/go/bin:$PATH"\n' >> "$HOME/.profile"
export PATH="$HOME/.bun/bin:/usr/local/go/bin:$PATH"
go version
bun --version
```

Install Caddy from its official Debian and Ubuntu package repository:

```sh
sudo apt-get install --yes debian-keyring debian-archive-keyring apt-transport-https gnupg
curl -1sLf https://dl.cloudsmith.io/public/caddy/stable/gpg.key | sudo gpg --dearmor -o /usr/share/keyrings/caddy-stable-archive-keyring.gpg
curl -1sLf https://dl.cloudsmith.io/public/caddy/stable/debian.deb.txt | sudo tee /etc/apt/sources.list.d/caddy-stable.list
sudo chmod o+r /usr/share/keyrings/caddy-stable-archive-keyring.gpg
sudo chmod o+r /etc/apt/sources.list.d/caddy-stable.list
sudo apt-get update
sudo apt-get install --yes caddy
```

## Create the bare repository and install its hook

Create the deploy directories as the SSH account. Caddy needs read and directory traversal access; mode `0755` provides that access for the static files.

```sh
sudo install -d -o "$USER" -g "$USER" -m 0755 /srv/git /srv/quill /srv/quill/releases
git init --bare /srv/git/quill.git
git --git-dir=/srv/git/quill.git symbolic-ref HEAD refs/heads/main
cat > /srv/git/quill.git/deploy.conf <<'EOF'
DEPLOY_DIR=/srv/quill
EOF
install -m 0755 /tmp/post-receive /srv/git/quill.git/hooks/post-receive
```

The hook deploys only when a push updates `refs/heads/main`. Git ignores a `post-receive` exit status after updating the ref, so a deployment failure does not make the push fail. Read the hook's `DEPLOY FAILED` message in the push output or VPS logs.

## Install the Caddyfile

Install the file copied earlier, then reload Caddy:

```sh
sudo install -m 0644 /tmp/Caddyfile /etc/caddy/Caddyfile
sudo caddy validate --config /etc/caddy/Caddyfile --adapter caddyfile
sudo systemctl reload caddy
```

The Caddyfile contents are:

```caddyfile
quill.dfg.rocks {
    root /srv/quill/current
    file_server
}
```

The `file_server` reads files from the configured filesystem root. The deploy hook points that root through `current` at a release directory. The post-swap HTTPS check verifies that Caddy follows the symlink and serves the new `index.html` on the VPS.

## Push the first release

On your workstation, add the bare repository as a remote and push the current branch as `main`:

```sh
git remote add vps deployer@your-vps:/srv/git/quill.git
git push vps HEAD:main
```

The hook installs dependencies from `playground/bun.lock`, builds the playground, and checks `https://quill.dfg.rocks/` after switching `current`. It retries three times, then requires the served index to match the new release and reference an asset that exists there but is absent from the previous index. It retains the five newest release directories. A failed build leaves `current` unchanged. A failed health check prints an error and restores the previous `current` symlink when one exists.

You can also run the build script by hand from a checkout on the VPS:

```sh
DEPLOY_DIR=/srv/quill ./deploy/deploy.sh
```

To exercise the build and local file swap without a live Caddy service, set `DEPLOY_HEALTH_URL` to a local HTTP endpoint that serves the release. The normal health check targets `https://quill.dfg.rocks/`.
