# knowledge-frontend (Angular)

The user interface of The Knowledge: Angular with Carbide NG (`@odinscode/carbide-ng-*`, from npm). The backend (`/api/auth`, `/api/v1`) stays unchanged.

Standalone components, zoneless, OnPush, signals, valibot for every server response, texts only from the catalogs in `src/app/i18n/catalog/` (de, en, es; the backend's error codes are translated there).

## Getting started

```bash
pnpm install
pnpm start       # port 4200, forwards /api and /mcp as configured in proxy.conf.json
```

## Checks

```bash
pnpm check       # Biome
pnpm typecheck
pnpm test        # Vitest via ng test
pnpm build
as-casts .       # no type assertions
```

## Layout

- `src/app/api/` HTTP layer (`Api`, `ApiError`), session, installation settings, shell appearance
- `src/app/i18n/` catalog, translation, formatting
- `src/app/layout/` shell with menu, user menu, dialogs for language and appearance
- `src/app/pages/` one page per folder, each loaded via `loadComponent`
