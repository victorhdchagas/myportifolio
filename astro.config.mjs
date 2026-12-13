// @ts-check
import { defineConfig } from 'astro/config';
import db from '@astrojs/db';
import icon from 'astro-icon';

// https://astro.build/config
export default defineConfig({
  site: 'https://victorhugo.info',
  integrations: [db(), icon()],
  image: {
    // Enable image optimization
    service: {
      entrypoint: 'astro/assets/services/sharp'
    }
  },
  vite: {
    server: {
      proxy: {
        // Rotas dinâmicas vão para o servidor Go de signaling/ (CRM de links
        // e admin). Em produção quem faz esse papel é o nginx.conf. Suba o Go
        // com scripts/dev-local.sh antes do `pnpm dev`.
        '/api/': 'http://127.0.0.1:8090',
        '/reuniao/admin/api/': 'http://127.0.0.1:8090',
        '/tapin/admin/api/': 'http://127.0.0.1:8090'
      }
    }
  }
});
