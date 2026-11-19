# bctl — BeCounted CLI

Client terminal de BeCounted. Binaire `bctl`, code dans `api/cmd/bctl/`, client HTTP dans `api/internal/cli/`.

Référence d'implémentation : le code fait foi. Spec de design : [features/bctl.md](../features/bctl.md).

## Install

```bash
curl -fsSL https://ostrakon.dev/install.sh | sh
```

Installe la dernière release dans `~/.local/bin` (sans sudo), après vérification du checksum. Variables : `BCTL_VERSION` (ex. `v0.7.0`), `BCTL_INSTALL_DIR`. Les archives (linux/darwin, amd64/arm64) et `SHA256SUMS` sont aussi sur la page des releases GitHub. Détails : [features/bctl-release.md](../features/bctl-release.md).

`go install github.com/hokanosekai/becounted/api/cmd/bctl@main` (ou `@<commit>`) fonctionne aussi et produit `bctl` ; `@vX.Y.Z` ne résout pas : le module vit dans `api/` et les tags du repo ne sont pas `api/vX.Y.Z`.

## Build

```bash
cd api && make build-cli    # → api/bin/bctl
```

La cible `build-cli` existe uniquement dans `api/Makefile` (pas dans le Makefile racine). Elle injecte `main.Version` (`git describe --tags --always --dirty`), `main.Commit` et `main.BuildDate` via `-ldflags`. Sans ldflags, `bctl version` retombe sur `debug.ReadBuildInfo`.

```bash
# équivalent manuel
cd api && go build -o bin/bctl ./cmd/bctl
```

## Auth

BeCounted utilise l'**OSP (One-Shot Password)** : pas de couple email/password. L'OSP est la seule façon de se connecter.

### Flow humain (OSP → JWT)

```bash
bctl register                 # POST /auth/register → affiche account_id + OSP
bctl login --osp <osp>        # POST /auth/login → stocke les tokens
bctl logout                   # supprime les tokens locaux
bctl logout --all             # POST /auth/logout-all puis supprime les tokens
```

- `bctl login` sans `--osp` prompt l'OSP sur stdin.
- Les tokens sont écrits dans `~/.config/bctl/auth.json` (permissions `0600`) : `access_token`, `refresh_token`, `expires_in`, `saved_at`.
- `register` affiche l'OSP mais **ne le stocke pas** — c'est à l'utilisateur de le conserver.

### Flow agent (API key)

```bash
export BCTL_API_KEY=sk_...
bctl triggers list
```

Résolution de l'auth, par ordre de priorité :

1. Flag `--api-key <key>`
2. Flag `--api-key-file <path>`
3. Env `BCTL_API_KEY`
4. `api_key_file` du fichier de config (ou env `BCTL_API_KEY_FILE`), puis `api_key` écrit à la main dans le fichier
5. Tokens JWT de `~/.config/bctl/auth.json`

Header envoyé : `X-API-Key: <key>` pour une API key, `Authorization: Bearer <token>` pour un JWT.

### `bctl auth status`

```bash
bctl auth status
```

Affiche account ID, plan, méthode d'auth (`jwt` / `api-key` / `none`) et limites du plan (RPM, max triggers, rétention). Sortie JSON avec `--output json`.

### `bctl auth rotate`

```bash
bctl auth rotate              # POST /auth/rotate → affiche le nouvel OSP
```

Révoque tous les refresh tokens (l'ancien OSP ne connecte plus) ; les access tokens déjà émis restent valides jusqu'à leur expiration (15 min max). `--quiet` n'affiche que l'OSP.

## Flags globaux

| Flag | Court | Défaut | Description |
|------|-------|--------|-------------|
| `--output` | `-o` | auto | Format : `json`, `table`, `csv` |
| `--api-key` | — | — | API key (prioritaire sur tout le reste ; préférer `--api-key-file` ou l'env, argv est visible) |
| `--api-key-file` | — | — | Fichier contenant la clé (espaces de fin ignorés) |
| `--endpoint` | — | `https://ostrakon.dev/api/v1` | URL de base de l'API |
| `--timeout` | — | `10s` | Timeout total d'une requête (`0` = aucun). Dépassement → exit 7 |
| `--connect-timeout` | — | `5s` | Timeout de connexion TCP/TLS (`0` = aucun) |
| `--quiet` | `-q` | `false` | Sortie minimale (voir ci-dessous) |

## Output

### Résolution du format

Priorité : `--output` → `output` du fichier de config → détection TTY.

- stdout est un terminal → `table`
- stdout est un pipe → `json`

Valeurs inconnues de `--output` : retombent sur le rendu table.

### Enveloppe JSON

Objet :

```json
{ "data": { "...": "..." } }
```

Liste paginée :

```json
{
  "data": [ "..." ],
  "cursor": { "next": "2024-01-15T10:29:00Z", "has_more": true }
}
```

Erreur (stderr) :

```json
{ "error": { "code": "auth_expired", "message": "Session expired, run bctl login" } }
```

En mode `--quiet`, l'enveloppe `data` est supprimée : objets et listes sont émis bruts.

### Effet de `--quiet` par commande

| Commande | Sortie |
|----------|--------|
| `register`, `auth rotate` | OSP seul |
| `triggers create`, `groups create` | ID créé seul |
| `api-keys create` | clé seule |
| `version` | version seule |
| `login`, `logout`, `events send`, `delete`, `revoke` | rien |
| `list` (format json) | tableau JSON brut, sans enveloppe |

### Codes de sortie

| Code | Signification |
|------|---------------|
| 0 | Succès (HTTP 2xx) |
| 1 | Erreur générale (400, 5xx, erreur locale/flag/réseau) |
| 2 | Auth (HTTP 401) |
| 3 | Forbidden (HTTP 403) |
| 4 | Not found (HTTP 404) |
| 5 | Conflict (HTTP 409) |
| 6 | Rate limited (HTTP 429) |

Erreurs affichées sur stderr : `Error: <message>` en TTY, enveloppe JSON sinon.

## Commandes

### Comptes

| Commande | Route | Description |
|----------|-------|-------------|
| `bctl register` | `POST /auth/register` | Crée un compte, affiche account ID + OSP |
| `bctl login [--osp <osp>]` | `POST /auth/login` | Auth OSP, stocke les tokens |
| `bctl logout [--all]` | `POST /auth/logout-all` (si `--all`) | Supprime les tokens locaux |
| `bctl auth status` | `GET /auth/me` | Compte, plan, méthode d'auth, limites |
| `bctl auth rotate` | `POST /auth/rotate` | Rotation OSP (JWT requis), affiche le nouvel OSP |
| `bctl account me` | `GET /auth/me` | ID, plan, RPM, max triggers, rétention, date de création |
| `bctl account usage` | `GET /account/usage` | Triggers, events, RPM (courant / max) |

### Triggers

| Commande | Route | Flags |
|----------|-------|-------|
| `bctl triggers list` | `GET /triggers` | — |
| `bctl triggers get <id>` | `GET /triggers/:id` | — |
| `bctl triggers create` | `POST /triggers` | `--name` (requis), `--color`, `--description`, `--tags a,b` |
| `bctl triggers update <id>` | `PATCH /triggers/:id` | `--name`, `--color`, `--description`, `--tags`, `--group <id>` |
| `bctl triggers delete <id>` | `DELETE /triggers/:id` | `--force` (skip confirmation) |
| `bctl triggers metadata <id>` | `GET /triggers/:id/metadata` | — |

- `list` (table) : ID tronqué à 8 caractères, Name, Events, Group.
- L'assignation à un groupe passe par `triggers update --group <id>` (mappé sur `group_id`), pas au create.
- `delete` demande confirmation uniquement si stdout est un TTY ; `--force` la skip.
- `update` exige au moins un flag, sinon erreur.

### Events

| Commande | Route | Flags |
|----------|-------|-------|
| `bctl events send <trigger-or-alias>` | `POST /triggers/:id/events` | `--meta k=v`, `--meta-str k=v`, `--meta-json <json\|->`, `--aliases-file`, `--hook` |
| `bctl events send <trigger-or-alias> --batch <file\|->` | `POST /triggers/:id/events/batch` | `--batch <file>` (`-` = stdin) |
| `bctl events list <trigger-id>` | `GET /triggers/:id/events` | `--from`, `--to`, `--filter <json>`, `--sort asc\|desc`, `--limit <n>`, `--cursor <ts>` |
| `bctl events stats <trigger-id>` | `GET /triggers/:id/stats` | `--from`, `--to`, `--interval <dur>`, `--filter <json>` |

- `--meta k=v` (`StringArray`, répétable, les virgules restent dans la valeur). Une valeur qui est du JSON valide (nombre, `true`, `null`, objet, tableau) part typée ; sinon string. `--meta-str k=v` force une string. `--meta-json '{...}'` (ou `-` pour stdin) fournit un objet ; les clés de `--meta`/`--meta-str` l'emportent.
- Alias : l'argument est un UUID (inchangé) ou un slug résolu via `aliases` du fichier de config (`bctl config set alias.<slug> <uuid>`, `bctl config unset alias.<slug>`, `bctl config list`) ou `--aliases-file` / `aliases_file` (objet `{slug: uuid}`, JSON ou YAML, prioritaire). Slug inconnu → erreur avant tout appel réseau.
- `-o json` affiche le corps de la réponse de l'API (dans l'enveloppe `data`).

#### Mode hook (`--hook`)

Remplace un `curl` fire-and-forget dans un hook ou un script : silencieux, toujours exit 0, détaché en arrière-plan.

- Échecs (HTTP non 2xx, timeout, alias inconnu, entrée invalide) ajoutés à `$XDG_STATE_HOME/bctl/failed.log` (défaut `~/.local/state/bctl/failed.log`, `0600`), plafonné aux dernières 200 lignes. Flags `--fail-log`, `--fail-log-max-lines` ; config `fail_log`, `fail_log_max_lines`.
- Métadonnées ajoutées : `host` et `ts` (RFC3339 UTC), sauf si fournies. Corps > 4096 octets (`--max-body`, config `max_body_bytes`) remplacé par `{"truncated": true, "original_bytes": n, host, ts}`.
- `--sync` : mêmes sémantiques, mais au premier plan. `--strict` : au premier plan, vrais exit codes (échecs toujours loggés). `--sync` et `--strict` exigent `--hook`. `--hook` n'accepte pas `--batch`.
- Mécanisme : le parent valide, résout l'alias, construit le corps, puis relance `bctl events send <uuid> --hook --sync --payload-stdin` (flag caché) dans une nouvelle session (`Setsid`), corps passé sur stdin par pipe, et retourne tout de suite. La clé `--api-key` passe au fils par l'env, jamais par argv. Mesuré : retour du parent en 6-9 ms.

```bash
bctl events send pc-hit --hook --meta-str cmd="$cmd" --meta exit=$?
echo '{"k":"v"}' | bctl events send pc-hit --meta-json - --strict
```

Exit codes : 0 ok, 1 erreur générique, 2 401, 3 403, 4 404, 5 409, 6 429, 7 timeout.

- Temps : relatif (`now-1h`, `now-7d`) ou absolu (RFC3339).
- `list` (table) : Time, Metadata (tronqué à 60 caractères) ; si `has_more`, affiche `--cursor <next>`.
- `stats` (table) : Trigger, Period, Total, puis buckets Time / Count.

Batch file schema :

```json
{
  "events": [
    { "metadata": { "source": "cli", "user_id": "abc" } },
    { "metadata": { "source": "cli", "user_id": "def" } }
  ]
}
```

Sortie batch : `Accepted <n>/<total>` (ou JSON avec `--output json`).

### Groups

| Commande | Route | Flags |
|----------|-------|-------|
| `bctl groups list` | `GET /groups` | — |
| `bctl groups get <id>` | `GET /groups/:id` | — |
| `bctl groups create` | `POST /groups` | `--name`, `--color`, `--icon` (tous requis) |
| `bctl groups update <id>` | `PATCH /groups/:id` | `--name`, `--color`, `--icon` |
| `bctl groups delete <id>` | `DELETE /groups/:id` | `--force` |
| `bctl groups triggers <id>` | `GET /groups/:id/triggers` | — |
| `bctl groups stats <id>` | `GET /groups/:id/stats` | `--from`, `--to`, `--interval <dur>` |

- `list` (table) : ID (8 car.), Name, Color, Icon, Triggers, Events.
- `groups update` exige au moins un flag.

### API keys

| Commande | Route | Flags |
|----------|-------|-------|
| `bctl api-keys list` | `GET /keys` | — |
| `bctl api-keys create` | `POST /keys` | `--name`, `--scopes` (tous requis) |
| `bctl api-keys revoke <id>` | `DELETE /keys/:id` | — |

- Scopes : virgule-séparés, format API (`trigger:read:*,trigger:hit:*`).
- `create` affiche la clé une seule fois ; `--quiet` n'affiche que la clé.
- Auth JWT requise côté serveur : une API key ne peut pas gérer d'autres API keys (403 → exit 3).

### Config

| Commande | Description |
|----------|-------------|
| `bctl config set <key> <value>` | Écrit une valeur (`endpoint`, `output`, `timeout`, `connect_timeout`, `api_key_file`, `aliases_file`, `fail_log`, `fail_log_max_lines`, `max_body_bytes`, `alias.<slug>`) |
| `bctl config unset <key>` | Supprime un alias ou remet une clé à son défaut |
| `bctl config get <key>` | Lit une valeur (sortie brute, ignore `--output`) |
| `bctl config list` | Affiche toute la config (table ou JSON) |

### Version

```bash
bctl version                  # affiche la version seule
bctl version --output json    # {"data": {"version": "..."}}
bctl version --quiet          # version seule
```

La version vient de `main.Version` (injectée au build via `-ldflags`, défaut `dev`). Si elle est vide, `unknown` est affiché.

## PATCH semantics

`triggers update` utilise un mapping tri-state : `cmd.Flags().Changed()` détecte la présence du flag, la valeur distingue set vs null.

| Flag | JSON envoyé |
|------|-------------|
| `--name "foo"` | `{"name": "foo"}` |
| `--name ""` | `{"name": null}` |
| flag omis | champ absent |

Champs concernés : `name`, `color`, `description`, `group` (→ `group_id`), `tags` (vide → `null`, sinon split virgule).

`groups update` utilise un mapping direct : flag présent → valeur envoyée telle quelle, y compris `""`. Pas de support du `null` explicite (voir Limites).

## Config

Fichier : `~/.config/bctl/config.yaml` (permissions `0600`, resserrées à chaque écriture).

```yaml
endpoint: https://ostrakon.dev/api/v1
output: table
timeout: 10s
connect_timeout: 5s
aliases:
  pc-hit: 7c9e6679-7425-40de-944b-e07fc1f90ae7
```

Cascade : flag CLI → env `BCTL_*` → fichier → défaut.

| Paramètre | Flag | Env | Défaut |
|-----------|------|-----|--------|
| Endpoint | `--endpoint` | `BCTL_ENDPOINT` | `https://ostrakon.dev/api/v1` |
| Timeout | `--timeout` | `BCTL_TIMEOUT` | `10s` |
| Connect timeout | `--connect-timeout` | `BCTL_CONNECT_TIMEOUT` | `5s` |
| API key file | `--api-key-file` | `BCTL_API_KEY_FILE` | — |
| Output | `--output` | `BCTL_OUTPUT` | auto (TTY) |
| API key | `--api-key` | `BCTL_API_KEY` | — (jamais persistée) |

## Limites connues / écarts avec la spec

Comportements du code qui divergent de [features/bctl.md](../features/bctl.md) :

- **Pas de refresh automatique.** `refresh_token` est stocké mais jamais utilisé ; `Tokens.IsExpired()` existe et n'est pas appelé. Un JWT expiré renvoie 401 → exit 2, il faut relancer `bctl login`.
- **`register` ne stocke pas l'OSP** dans `auth.json` — il l'affiche seulement.
- **Restrictions JWT-only non pré-vérifiées** localement : c'est le serveur qui répond 403.
- **CSV partiel** : seules `triggers list`, `events list`, `events stats`, `groups list`, `api-keys list` ont un rendu CSV. Les autres commandes retombent sur le rendu table même avec `--output csv`.
