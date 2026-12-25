# legacy-map

Outil CLI Go qui capture et analyse les traces XDebug pour cartographier les flux d'exécution d'une application PHP (Symfony, Laravel, etc.).

## Architecture

- `internal/parser/` : parser du format trace_format=1 (TSV streaming, bufio.Scanner), lit `.xt` et `.xt.gz`
- `internal/filter/` : filtrage par namespace (trie), exclusion fonctions internes/bootstrap, collapse vendor closures, presets framework, détection composer.json, StreamKeeper
- `internal/calltree/` : construction CallTree, merge appels répétés, dédup external calls, détection services, diff de traces
- `internal/format/` : rendus tree ASCII / Mermaid sequenceDiagram / rapport Markdown / diff texte
- `internal/watcher/` : fsnotify watcher + ring buffer thread-safe (sync.RWMutex)
- `internal/mcp/` : MCP server (stdio) exposant les traces via 5 tools
- `internal/redact/` : masquage des valeurs (types par défaut, motifs de secrets même en mode révélé)
- `internal/runner/` : construction des commandes PHP tracées (`php -d …`, `docker compose exec`)
- `internal/overlay/` : overlay setup/teardown hors projet (ini, override compose, preuve git)
- `internal/doctor/` : faits XDebug/PHP et diagnostics

## Commandes

- `legacy-map setup` / `teardown` : overlay XDebug sur un service compose, écrit hors du projet, preuve git avant/après
- `legacy-map doctor` : explique pourquoi le tracing échoue et quoi changer
- `legacy-map init` : PHP local, écrit l'ini dans le dossier d'état du projet (aucun fichier du projet modifié)
- `legacy-map run -- php …` : trace une commande PHP (PHPUnit, console), ingère la trace, renvoie le code de sortie
- `legacy-map ingest <file>` : ingère une trace produite ailleurs
- `legacy-map parse <file.xt[.gz]>` : parse une trace (lecture seule), sortie JSON/tree/mermaid/markdown sur stdout (stats sur stderr)
- `legacy-map diff <a.xt> <b.xt>` : compare deux traces (fonctions apparues/disparues, call counts)
- `legacy-map watch <dir>` : surveille et parse en continu
- `legacy-map serve <dir>` : watcher + MCP server (stdio)
- `legacy-map setup-mcp [dir]` : configure Claude Code pour utiliser legacy-map comme MCP server

## Flags communs

- `--exclude-ns` : namespaces supplémentaires à exclure (ex: `Sentry\,Jean85\`)
- `--app-ns` : préfixes namespace applicatif (défaut: auto-détection composer.json PSR-4/PSR-0, sinon `App\`)
- `--preset` : preset framework ajoutant des exclusions (`symfony`, `laravel`)
- `--path-prefix` : préfixe à retirer des chemins (défaut: `/app/`)
- `--focus` : préfixes de fonctions à développer entièrement avec leurs valeurs (ex: `Vendor\Class::method`)
- `--format` : format de sortie de `parse` (`json` défaut, `tree`, `mermaid`, `markdown`) et `diff` (`text` défaut, `json`)
- `--buffer-size` : nombre de traces en mémoire (défaut: 20, pour watch/serve)
- `--http-timeout` : timeout HTTP par défaut pour trigger_trace en secondes (défaut: 30, pour serve)

## Conventions

- Plan first, wait for explicit approval before coding
- Tests unitaires pour le parser et le filtre (composants critiques)
- Le parser doit streamer le fichier — ne jamais charger un .xt en mémoire
- Le filtrage en streaming passe par `filter.StreamKeeper` (pas `ShouldKeep` seul) : il conserve les appels vendor exclus appelés directement depuis du code app, sinon les external calls disparaissent de l'arbre
- Les TraceResult sont stockés dans un ring buffer thread-safe (sync.RWMutex)
- Les valeurs de params/return sont masquées par défaut (types ; nombres/booléens visibles) ; `--reveal` ne révèle que sous `--focus`, motifs de secrets toujours masqués
- Rétention : après ingestion (watch/serve/run/ingest), le `.xt` brut est supprimé et seul l'artefact masqué est gardé dans `<dir>/.legacy-map/artifacts/` (`--keep-raw` pour garder le brut) ; `parse` ne supprime rien
- Le watcher n'abandonne jamais une trace en cours d'écriture ; sans `TRACE END`, instantané partiel après `--stall-timeout`
- Les appels répétés consécutifs sont mergés (call_count) ; les sous-arbres identiques sont collapsés (repeat_count)
- Les appels vendor faits depuis du code app sont des enfants `external: true` placés dans l'ordre d'appel ; le code App appelé à l'intérieur d'un vendor y est rattaché comme enfant (jamais perdu) ; `external_calls` garde la liste dédupliquée par nœud
- `--focus` (CLI) / `focus` (trigger_trace) : le sous-arbre de l'appel ciblé est gardé entier (vendor et namespaces exclus compris, hors fonctions internes PHP), sans collapse
- Chaque sortie JSON porte `schema_version` (2 depuis les externes ordonnés), un `filter_report` (appels écartés par règle) et des `warnings` (ex. aucune ligne de retour → `xdebug.collect_return=1`)
- Les fixtures de tests vivent dans `testdata/` (whitelistées dans .gitignore malgré la règle `*.xt`)
- Les tests d'intégration sur traces réelles utilisent la variable d'env `LEGACY_MAP_REAL_TRACES`

## MCP Tools

- `trigger_trace(url, method, body, headers, timeout, focus, warmup)` : requête HTTP tracée, corrélée par run-id (`XDEBUG_TRACE=<run id>`, retrouvé dans le nom via `%R`), HEAD non tracé de préchauffage
- `trace_command(php_args, compose_service, focus, timeout, warmup)` : script PHP du projet tracé (pas d'option php, pas de chemin absolu ni `..`)
- `get_last_trace(n, run_id)` : N dernières traces (ordre mtime) ou la trace d'un run
- `get_trace_by_uri(uri, limit)` : recherche partielle par URI (limit défaut: 1)
- `list_traces()` : métadonnées, y compris les ingestions en cours (`status: ingesting|failed|ready|incomplete`)

## Build & Test

```bash
make build    # ou: go build -o legacy-map .
make test     # ou: go test ./...
make install  # go install avec version injectée
```

CI GitHub Actions : gofmt + build + vet + test -race sur chaque push/PR.
Release : tag `v*` → GoReleaser publie les binaires (linux/darwin/windows, amd64/arm64).
