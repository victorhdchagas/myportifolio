# Agent Guidelines for wutachi-portifolio

**Framework**: Astro v5+ with TypeScript (strict) | **Package Manager**: pnpm | **Architecture**: Atomic Design + SOLID + TDD

## Commands
- **Dev**: `pnpm dev`
- **Build**: `pnpm build`
- **Test all**: `pnpm test`
- **Test single**: `pnpm test Button.test.ts` (run specific test file)
- **Lint**: `pnpm lint`
- **Format**: `pnpm format`
- **Type check**: `pnpm typecheck`

## Code Style Guidelines
- **Imports**: Group by external libs, then internal (atoms/molecules/organisms), then utils. Use absolute paths.
- **Formatting**: Prettier with single quotes, no semicolons, 2-space tabs, 80 char width.
- **Types**: Strict TypeScript. Never use `any` - use `unknown` or specific unions. Interfaces over types.
- **Naming**: PascalCase for components, camelCase for props/functions, kebab-case for CSS classes.
- **Error Handling**: Use try/catch in async functions, throw descriptive errors.
- **Components**: One responsibility per component. Props optional for extension. Dependency injection via props.
- **Testing**: 100% coverage required. Test behavior not implementation. Use `@testing-library/astro`.

## Architecture Rules
- **Atomic Design**: atoms (no business logic) → molecules (simple logic) → organisms (state/API calls)
- **TDD Required**: Write failing test first, then minimal implementation, then refactor.
- **SOLID**: Single responsibility, Open for extension, Liskov substitution, Interface segregation, Dependency injection.

## File Structure
```
src/components/
├── atoms/     → Basic UI elements
├── molecules/ → Composed atoms
└── organisms/ → Complex components with state
src/tests/     → Mirror component structure
```

## Environment Variables
- `SITE_URL` (opcional): URL base usada pelo `scripts/generate-sitemap.js`
  (padrão `https://victorhugo.info`)
- As chaves sensíveis do CI (Docker Hub, Nostr) vivem nos secrets do GitHub

## Contact
- O formulário de contato foi **removido** (2026-10): a seção expõe apenas
  links diretos (e-mail, LinkedIn, GitHub, Nostr), vindos do banco.
- Histórico: já existiu `POST /api/contact` (Nodemailer/Gmail) e depois
  EmailJS client-side; ambos saíram junto com o formulário.

## Nostr Verification
- NIP-05 verification endpoint: `/.well-known/nostr.json`
- Returns JSON mapping usernames to public keys
- Enables `victor@victorhugo.info` Nostr identity verification
- Static JSON file for optimal performance

## Screen Share (privado)
- Páginas escondidas: `/reuniao` (sala) e `/reuniao/admin` (painel) — noindex,
  fora do sitemap, sem link no site
- Sinalização WebRTC no binário Go de `signaling/` (salas + relay), rodando
  no MESMO container: nginx serve o estático e faz proxy de `/reuniao/ws` e
  `/reuniao/admin/api/` para `127.0.0.1:8080` (ver `docker-entrypoint.sh`)
- Acesso por CHAVE por amigo, criada/revogada no painel admin (secret gerado
  pelo servidor, ~79 bits, mostrado uma única vez; no store só bcrypt).
  Senha de admin definida no primeiro acesso a `/reuniao/admin` (setup),
  com rate limit de 5 tentativas/min no login
- Persistência: `keys.json` em `/data` (VOLUME no Dockerfile — monte no
  CasaOS; sem volume, perde o cadastro ao recriar o container)
- Mídia é P2P (nada passa pelo servidor); STUN público, sem TURN — se algum
  amigo não conectar (NAT simétrico), o próximo passo é um coturn
- Modelo glare-free: quem assiste dispara a conexão para quem compartilha
- Testes do servidor: `cd signaling && go test`
