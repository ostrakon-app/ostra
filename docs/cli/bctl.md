# bctl — BeCounted CLI

Client terminal de BeCounted. Binaire `bctl`, code dans `api/cmd/cli/`, client HTTP dans `api/internal/cli/`.

Référence d'implémentation : le code fait foi. Spec de design : [features/bctl.md](../features/bctl.md).

## Build

```bash
cd api && make build-cli    # → api/bin/bctl
```

La cible `build-cli` existe uniquement dans `api/Makefile` (pas dans le Makefile racine). Elle injecte la version via `-ldflags "-X main.Version=$(git describe --tags --always --dirty)"`.

```bash
# équivalent manuel
cd api && go build -o bin/bctl ./cmd/cli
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
2. Env `BCTL_API_KEY`
3. Tokens JWT de `~/.config/bctl/auth.json`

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

Invalide toutes les sessions existantes. `--quiet` n'affiche que l'OSP.

## Flags globaux

| Flag | Court | Défaut | Description |
|------|-------|--------|-------------|
| `--output` | `-o` | auto | Format : `json`, `table`, `csv` |
| `--api-key` | — | — | API key (prioritaire sur `BCTL_API_KEY` et le JWT) |
| `--endpoint` | — | `http://localhost:3000/api/v1` | URL de base de l'API |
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
| `bctl events send <trigger-id>` | `POST /triggers/:id/events` | `--meta key=value` (répétable) |
| `bctl events send <trigger-id> --batch <file.json>` | `POST /triggers/:id/events/batch` | `--batch <file>` |
| `bctl events list <trigger-id>` | `GET /triggers/:id/events` | `--from`, `--to`, `--filter <json>`, `--sort asc\|desc`, `--limit <n>`, `--cursor <ts>` |
| `bctl events stats <trigger-id>` | `GET /triggers/:id/stats` | `--from`, `--to`, `--interval <dur>`, `--filter <json>` |

- `--meta` est un `StringSlice` : répéter le flag ou séparer par virgule (`--meta a=1,b=2`). Chaque entrée doit être `key=value`.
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
| `bctl config set <key> <value>` | Écrit une valeur (`endpoint`, `output`) |
| `bctl config get <key>` | Lit une valeur (sortie brute, ignore `--output`) |
| `bctl config list` | Affiche toute la config (table ou JSON) |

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

Fichier : `~/.config/bctl/config.yaml` (permissions `0644`).

```yaml
endpoint: http://localhost:3000/api/v1
output: table
```

Cascade : flag CLI → env `BCTL_*` → fichier → défaut.

| Paramètre | Flag | Env | Défaut |
|-----------|------|-----|--------|
| Endpoint | `--endpoint` | `BCTL_ENDPOINT` | `http://localhost:3000/api/v1` |
| Output | `--output` | `BCTL_OUTPUT` | auto (TTY) |
| API key | `--api-key` | `BCTL_API_KEY` | — (jamais persistée) |

## Limites connues / écarts avec la spec

Comportements du code qui divergent de [features/bctl.md](../features/bctl.md) :

- **Pas de refresh automatique.** `refresh_token` est stocké mais jamais utilisé ; `Tokens.IsExpired()` existe et n'est pas appelé. Un JWT expiré renvoie 401 → exit 2, il faut relancer `bctl login`.
- **`register` ne stocke pas l'OSP** dans `auth.json` — il l'affiche seulement.
- **`groups update` n'a pas la sémantique tri-state** : `--name ""` envoie `""` et non `null`.
- **`auth status` n'affiche pas l'expiration du token** (account, plan, méthode, limites uniquement).
- **Restrictions JWT-only non pré-vérifiées** localement : c'est le serveur qui répond 403.
- **CSV partiel** : seules `triggers list`, `events list`, `events stats`, `groups list`, `api-keys list` ont un rendu CSV. Les autres commandes retombent sur le rendu table même avec `--output csv`.
- **Pas de commande `version`** : `main.Version` est injecté au build mais non exposé par une sous-commande.
- **Erreurs locales silencieuses** : `SilenceErrors` est actif et `main` fait `os.Exit(1)` sans afficher l'erreur. Les erreurs de validation (`no fields to update`, `OSP is required`), de fichier batch ou réseau sortent en code 1 sans message. Seules les erreurs HTTP passent par `handleAPIError`, qui affiche puis quitte.
