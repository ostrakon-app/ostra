# CLI (ostra)

`ostra` est le client en ligne de commande de Ostrakon. L'API reste le produit : tout ce que fait `ostra` se fait aussi avec `curl`. Ce guide montre les deux côte à côte, pour la même requête.

Référence complète des commandes et des options : [`docs/cli/ostra.md`](https://github.com/ostrakon-app/ostrakon/blob/main/docs/cli/ostra.md) dans le dépôt.

## Installer

```bash
curl -fsSL https://ostrakon.dev/install.sh | sh
```

Le script installe la version déployée sur le site dans `~/.local/bin` (sans sudo) après avoir vérifié le checksum de l'archive. Rien n'est téléchargé depuis GitHub : les binaires sont servis par le site sous `/bctl/`. Seule la version actuellement déployée est servie. Linux et macOS, amd64 et arm64. Vérifiez l'installation :

```bash
ostra version
```

Autres voies :

- **Téléchargement manuel** : archives `bctl_<version>_<os>_<arch>.tar.gz` et `SHA256SUMS` sous `https://ostrakon.dev/bctl/<version>/` (`/bctl/latest/VERSION` donne la version déployée). Vérifiez avec `sha256sum --ignore-missing -c SHA256SUMS` (macOS : `shasum -a 256 -c SHA256SUMS`). `SHA256SUMS` vient du même site que les archives : il détecte un fichier corrompu, pas un site compromis.
- **Version plus ancienne** : seule la version déployée est servie. Les anciennes sont dans les releases GitHub pour les personnes qui ont accès au dépôt, sinon `go install`.
- **Go** : `go install github.com/ostrakon-app/ostrakon/api/cmd/ostra@main` (ou `@<commit>`). `@vX.Y.Z` ne fonctionne pas pour ce sous-module : `install.sh` est la voie officielle.

### Mettre à jour ostra

```bash
ostra update            # installs the version deployed on the site (vOLD -> vNEW)
ostra update --check    # check only: exit code 10 if an update exists
```

La commande lit `/bctl/latest/VERSION`, vérifie le checksum de l'archive, puis remplace le binaire en place (écriture à côté, puis renommage). Si le binaire est dans un dossier non inscriptible (chemin système, gestionnaire de paquets), rien n'est modifié : relancez `install.sh` ou utilisez `sudo`. Un build de dev (`dev`, `git describe`) refuse sans `--force`. Seule la version déployée est servie. Pas de mise à jour automatique, `BCTL_BASE_URL` change la racine des téléchargements. Détails : [`docs/cli/ostra.md`](https://github.com/ostrakon-app/ostrakon/blob/main/docs/cli/ostra.md).

### Complétion du shell

```bash
source <(ostra completion bash)                              # bash, current session
source <(ostra completion zsh)                               # zsh, current session
ostra completion fish | source                               # fish, current session
ostra completion fish > ~/.config/fish/completions/ostra.fish # fish, permanent
```

Pour les autres cas permanents (bash, zsh), `ostra completion <shell> --help` donne les instructions.

## Choisir l'endpoint de l'API

`ostra` n'a pas d'endpoint par défaut. Définissez-le une fois, ou passez-le à chaque appel :

```bash
ostra config set endpoint https://ostrakon.example.com/api/v1
ostra triggers list --endpoint https://ostrakon.example.com/api/v1   # one call
export OSTRA_ENDPOINT=https://ostrakon.example.com/api/v1            # the session
```

Sans endpoint, une commande qui appelle l'API échoue avec le code de sortie 1 et indique comment le définir. `ostra version`, `ostra config` et `ostra completion` fonctionnent sans.

## S'authentifier avec une clé API

Pour un script, un hook ou un serveur, utilisez une clé API (voir [Clés API](/docs/guides/api-keys)). Créez-la dans l'interface web (**Paramètres** > **Développeur** > **Clés API**) ou avec `ostra` après un `ostra login` :

```bash
ostra api-keys create --name my-script --scopes "trigger:hit:*"
```

La clé n'est affichée qu'une fois. Le scope `trigger:hit:<id>` (ou `trigger:hit:*`) suffit pour envoyer des événements.

Rangez-la dans un fichier lisible par vous seul, puis pointez `ostra` dessus :

```bash
mkdir -p ~/.config/ostra
(umask 077; printf '%s' "sk_..." > ~/.config/ostra/key)
ostra config set api_key_file ~/.config/ostra/key
```

Ou passez-la par l'environnement : `export OSTRA_API_KEY=sk_...`. Évitez `--api-key sk_...` : les arguments de la ligne de commande sont visibles des autres utilisateurs de la machine.

Avec `curl`, la clé part dans l'en-tête `X-API-Key`. Dans les exemples suivants :

```bash
BC_URL=https://ostrakon.example.com/api/v1
BC_KEY=sk_...                       # your API key
TRIGGER=<trigger-uuid>
```

## Recette 1 : un événement simple

```bash
# curl
curl -X POST "$BC_URL/triggers/$TRIGGER/events" \
  -H "X-API-Key: $BC_KEY" \
  -H "Content-Type: application/json" \
  -d '{}'

# ostra
ostra events send "$TRIGGER"
```

## Recette 2 : des métadonnées typées

```bash
# curl
curl -X POST "$BC_URL/triggers/$TRIGGER/events" \
  -H "X-API-Key: $BC_KEY" \
  -H "Content-Type: application/json" \
  -d '{"metadata": {"source": "deploy", "duration_ms": 1840, "ok": true}}'

# ostra
ostra events send "$TRIGGER" \
  --meta source=deploy --meta duration_ms=1840 --meta ok=true
```

Avec `--meta`, une valeur qui est du JSON valide part typée : `1840` est un nombre, `true` un booléen, `deploy` une chaîne. Pour forcer une chaîne (une version `1.0`, un identifiant numérique), utilisez `--meta-str version=1.0`. Pour un objet complet, `--meta-json '{"a": 1}'`, ou `--meta-json -` pour le lire sur l'entrée standard :

```bash
echo '{"source": "cron", "n": 3}' | ostra events send "$TRIGGER" --meta-json -
```

## Recette 3 : envoyer sans jamais gêner (hook git, fonction shell)

Un hook ne doit ni ralentir votre commande ni échouer si le réseau est coupé.

```bash
# curl: in the background, capped at 3 s, silent (jq escapes the values)
curl -fsS -m 3 -X POST "$BC_URL/triggers/$TRIGGER/events" \
  -H "X-API-Key: $BC_KEY" \
  -H "Content-Type: application/json" \
  -d "$(jq -nc --arg repo "$(basename "$PWD")" --arg branch "$(git branch --show-current)" \
        '{metadata: {repo: $repo, branch: $branch}}')" >/dev/null 2>&1 &

# ostra: an alias instead of the UUID, then --hook
ostra config set alias.commits "$TRIGGER"
ostra events send commits --hook \
  --meta-str repo="$(basename "$PWD")" --meta-str branch="$(git branch --show-current)"
```

`--hook` rend l'envoi silencieux, toujours en code de sortie 0, et le détache en arrière-plan (retour en quelques millisecondes). Il ajoute `host` et `ts` aux métadonnées. Les échecs ne sont pas perdus : ils sont ajoutés à `~/.local/state/ostra/failed.log` (les 200 dernières lignes). Avec `--strict`, `ostra` reste au premier plan et renvoie les vrais codes de sortie.

Un hook git, `.git/hooks/post-commit` :

```bash
#!/bin/sh
ostra events send commits --hook \
  --meta-str repo="$(basename "$PWD")" --meta-str branch="$(git branch --show-current)"
```

Une fonction shell (bash, zsh) :

```bash
hit() { ostra events send pc-hit --hook --meta-str cmd="$1" --meta exit="${2:-0}"; }
```

## Lire ses données

```bash
# curl
curl -H "X-API-Key: $BC_KEY" "$BC_URL/triggers/$TRIGGER/stats?from=now-24h&interval=1h"

# ostra
ostra events stats "$TRIGGER" --from now-24h --interval 1h

# sum a numeric metadata key (BEC-312): the value column holds the sum
ostra events stats "$TRIGGER" --from now-168h --interval 1d --measure sum:cost_usd
```

`--measure` prend `count` (par défaut) ou `sum:<clé>` : avec une somme, le tableau et le CSV ont une colonne `Value` et l'en-tête affiche le total. Une mesure invalide est signalée avec le message de l'API (`400`).

La lecture demande le scope `trigger:stats:<id>`. Quand la sortie est redirigée (pipe), `ostra` écrit du JSON ; dans un terminal, un tableau. `-o json`, `-o table` ou `-o csv` (commandes tabulaires) forcent le format.

## Définir son nom d'affichage

Les membres de vos organisations et les personnes que vous invitez voient votre identifiant de compte par défaut. Un nom d'affichage le remplace. Il est optionnel, de 20 caractères maximum (lettres, chiffres, espace, `-`, `_`, `.`), et non unique.

```bash
# curl (BC_TOKEN: the access token of your login session)
curl -X PATCH -H "Authorization: Bearer $BC_TOKEN" -H "Content-Type: application/json" \
  -d '{"display_name": "Alice"}' "$BC_URL/auth/me"

# ostra
ostra account set-name Alice
ostra account set-name --clear
ostra account me
```

Définir le nom demande un JWT : avec une clé API, `ostra account set-name` échoue en local avec le code de sortie 3. `ostra account me` affiche le nom quand il y en a un.

## Suivre les événements en direct

```bash
# Every trigger you can read (trigger:stats scope on all triggers)
ostra events stream

# One trigger, by alias or UUID
ostra events stream commits

# One JSON object per line, for jq
ostra events stream commits --json | jq -r '.metadata.cmd'

# Each event on its own, with its id and full metadata (debugging a hook)
ostra events stream commits --events --json
```

Une ligne par événement dans un terminal : heure, nom du trigger, résumé des métadonnées (un batch apparaît en une ligne `batch of <n> events`). `--json` (ou une sortie redirigée) écrit les messages du serveur au fil de l'eau, un par ligne. Les heartbeats ne sont jamais affichés. Après une coupure réseau ou un redémarrage du serveur, `ostra` se reconnecte avec un délai croissant (1 s à 30 s) et le signale sur stderr (`-q` le coupe). Le serveur ne numérote pas ses événements : la reprise par `Last-Event-ID` est impossible, ce qui s'est passé pendant la coupure n'est pas rejoué. `--events` suit chaque événement individuellement (une ligne par événement, `--json` pour l'événement complet avec son `id` et ses `metadata`) au lieu des batchs agrégés, comme `tail -f` : le serveur plafonne chaque connexion (100 événements par seconde par défaut), affiche `server dropped <n> events` sur stderr quand il en écarte, et les événements envoyés à l'instant de la connexion peuvent être manqués. Une erreur locale (le token rafraîchi ne peut pas être écrit sur disque) arrête avec le code 1 en nommant le fichier, sans nouvelle tentative. Ctrl+C s'arrête avec le code 0 ; un scope manquant sort en 3, une clé invalide ou expirée en 2 (lancer `ostra auth login`). `--timeout` ne s'applique pas au flux lui-même.

## Gérer les organisations

`ostra tenants` couvre les organisations, leurs membres et leurs invitations, avec les mêmes routes que l'app (voir [Organisations (Tenants)](/docs/guides/tenants)). Il fonctionne avec une session de connexion ou une clé API, chaque route vérifiant son scope ou votre rôle dans l'organisation : un refus affiche le message de l'API et sort avec le code 3.

```bash
# Organizations you belong to, then one in detail
ostra tenants list
ostra tenants get "$TENANT"

# Create, rename, delete (asks for confirmation, --yes for scripts)
ostra tenants create "Acme" --color "#6366f1"
ostra tenants update "$TENANT" --name "Acme Corp"
ostra tenants delete "$TENANT" --transfer-triggers

# Members: the first column of "members list" is the member id
ostra tenants members list "$TENANT"
ostra tenants members set-role "$TENANT" "$MEMBER" viewer
ostra tenants members remove "$TENANT" "$MEMBER"
ostra tenants leave "$TENANT"

# Invitations: create prints the token and the link, the invitee accepts
ostra tenants invitations create "$TENANT" --role member --expires-in 48
ostra tenants invitations list "$TENANT"
ostra tenants invitations revoke "$TENANT" "$INVITATION"
ostra tenants invitations show "$TOKEN"
ostra tenants invitations accept "$TOKEN"
```

`tenants create` prend le nom en argument, `--name` fonctionne toujours (les deux avec des valeurs différentes est une erreur). `tenants delete` demande `[y/N]` sauf avec `--yes` ; sans `--transfer-triggers`, les triggers sont supprimés avec leurs événements. `--description ""` et `--color ""` effacent la valeur. Le propriétaire ne peut pas quitter : supprimez l'organisation à la place.

## Gérer les panes

`ostra panes` liste, crée, modifie et supprime les panes d'Explore (voir [Panes](/docs/guides/panes)). Les panes sont réservés au JWT : avec une clé API, chaque commande `ostra panes` échoue en local avec `panes require a login session (ostra auth login), API keys are not accepted` (code de sortie 3), lancez d'abord `ostra login`.

```bash
# All your panes, or those of one trigger or group
ostra panes list
ostra panes list --trigger "$TRIGGER"
ostra panes list --group "$GROUP"

# Create, change, delete
ostra panes create --trigger "$TRIGGER" --name "Hourly activity" \
  --viz heatmap --dimension metadata.hour --cross metadata.weekday --interval 1h
ostra panes update "$PANE" --width full --range 7d
ostra panes delete "$PANE"
```

`panes update` conserve les champs de la config que vous ne passez pas (il lit d'abord le pane, l'API remplace toute la config). Le réordonnancement des panes n'existe que dans l'app.

## Quand préférer curl

- Un serveur ou un conteneur où vous ne pouvez rien installer : `curl` suffit, c'est la même API.
- Zéro dépendance : un script d'une ligne dans un cron ou une CI, sans télécharger de binaire.
- Un langage qui a déjà son client HTTP : appelez l'API directement.

Préférez `ostra` quand vous envoyez depuis un poste de travail ou un hook (alias, métadonnées typées sans JSON à échapper à la main, envoi détaché, journal des échecs) ou quand vous administrez triggers, groupes et clés depuis le terminal.

## Codes de sortie

| Code | Sens |
|------|------|
| 0 | Succès |
| 1 | Erreur générale (400, 5xx, option invalide, réseau) |
| 2 | Non authentifié (401) |
| 3 | Interdit (403) |
| 4 | Introuvable (404) |
| 5 | Conflit (409) |
| 6 | Limite de débit (429) |
| 7 | Délai dépassé (`--timeout`, 10 s par défaut) |
| 10 | `update --check` : une mise à jour existe (pas une erreur) |
