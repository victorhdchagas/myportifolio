// Gera as imagens Open Graph (1200x630) usando Puppeteer (já em devDependencies).
// Uso: node scripts/generate-og.mjs
import fs from 'fs'
import path from 'path'
import { fileURLToPath } from 'url'
import puppeteer from 'puppeteer'

const __dirname = path.dirname(fileURLToPath(import.meta.url))
const rootDir = path.join(__dirname, '..')
const publicDir = path.join(rootDir, 'public')
const tapinSvg = fs.readFileSync(path.join(publicDir, 'tapin-icon.svg'), 'utf8')

const portfolioHTML = `<!doctype html>
<html lang="pt-BR">
<head>
  <meta charset="utf-8" />
  <style>
    * { box-sizing: border-box; margin: 0; padding: 0; }
    body {
      width: 1200px;
      height: 630px;
      overflow: hidden;
      background: #111114;
      color: #fafafa;
      font-family: 'Inter', system-ui, -apple-system, 'Segoe UI', sans-serif;
      position: relative;
      display: flex;
      align-items: stretch;
    }
    .glow-a {
      position: absolute;
      width: 620px;
      height: 620px;
      top: -220px;
      right: -120px;
      border-radius: 999px;
      background: radial-gradient(circle, rgba(249, 115, 22, 0.24) 0%, rgba(249, 115, 22, 0) 68%);
    }
    .glow-b {
      position: absolute;
      width: 480px;
      height: 480px;
      bottom: -240px;
      left: -100px;
      border-radius: 999px;
      background: radial-gradient(circle, rgba(249, 115, 22, 0.12) 0%, rgba(249, 115, 22, 0) 70%);
    }
    .frame {
      position: relative;
      z-index: 1;
      width: 100%;
      padding: 68px 80px;
      display: flex;
      flex-direction: column;
      justify-content: space-between;
      border-bottom: 10px solid #f97316;
    }
    .top {
      display: flex;
      align-items: center;
      justify-content: space-between;
    }
    .brand {
      display: inline-flex;
      align-items: center;
      gap: 14px;
      font-size: 24px;
      font-weight: 700;
      letter-spacing: -0.02em;
      color: #fafafa;
    }
    .dot {
      width: 14px;
      height: 14px;
      border-radius: 999px;
      background: #f97316;
      box-shadow: 0 0 22px rgba(249, 115, 22, 0.7);
    }
    .domain {
      font-family: ui-monospace, 'JetBrains Mono', monospace;
      font-size: 21px;
      color: #a1a1aa;
      background: #18181e;
      border: 1px solid #27272f;
      padding: 10px 18px;
      border-radius: 999px;
    }
    .main {
      display: flex;
      flex-direction: column;
      gap: 22px;
      max-width: 960px;
    }
    .eyebrow {
      font-size: 18px;
      font-weight: 700;
      text-transform: uppercase;
      letter-spacing: 0.12em;
      color: #fb923c;
    }
    h1 {
      font-size: 68px;
      font-weight: 800;
      line-height: 1.06;
      letter-spacing: -0.035em;
      color: #ffffff;
    }
    .sub {
      font-size: 27px;
      line-height: 1.42;
      color: #b4b4be;
      max-width: 860px;
    }
    .bottom {
      display: flex;
      align-items: center;
      justify-content: space-between;
      padding-top: 24px;
      border-top: 1px solid #27272f;
    }
    .chips {
      display: flex;
      gap: 12px;
    }
    .chip {
      padding: 9px 16px;
      border-radius: 10px;
      background: #18181e;
      border: 1px solid #2b2b35;
      color: #e4e4e7;
      font-size: 18px;
      font-weight: 600;
    }
    .tagline {
      font-size: 19px;
      color: #a1a1aa;
      font-weight: 500;
    }
  </style>
</head>
<body>
  <div class="glow-a"></div>
  <div class="glow-b"></div>
  <div class="frame">
    <div class="top">
      <div class="brand"><span class="dot"></span>Victor Hugo</div>
      <div class="domain">victorhugo.info</div>
    </div>
    <div class="main">
      <div class="eyebrow">Desenvolvedor Fullstack</div>
      <h1>Produtos digitais e sistemas sob medida.</h1>
      <p class="sub">Software enxuto, rápido e feito para rodar de verdade — do protótipo à produção.</p>
    </div>
    <div class="bottom">
      <div class="chips">
        <span class="chip">Go</span>
        <span class="chip">TypeScript</span>
        <span class="chip">Astro</span>
        <span class="chip">PostgreSQL</span>
        <span class="chip">Docker</span>
      </div>
      <div class="tagline">Portfólio &amp; Adrift Notes</div>
    </div>
  </div>
</body>
</html>`

const tapinHTML = `<!doctype html>
<html lang="pt-BR">
<head>
  <meta charset="utf-8" />
  <style>
    * { box-sizing: border-box; margin: 0; padding: 0; }
    body {
      width: 1200px;
      height: 630px;
      overflow: hidden;
      background: #141417;
      color: #fafafa;
      font-family: 'Inter', system-ui, -apple-system, 'Segoe UI', sans-serif;
      position: relative;
      display: flex;
    }
    .glow {
      position: absolute;
      width: 660px;
      height: 660px;
      top: -180px;
      right: -140px;
      border-radius: 999px;
      background: radial-gradient(circle, rgba(212, 133, 92, 0.25) 0%, rgba(212, 133, 92, 0) 68%);
    }
    .frame {
      position: relative;
      z-index: 1;
      width: 100%;
      padding: 64px 78px;
      display: flex;
      flex-direction: column;
      justify-content: space-between;
      border-bottom: 10px solid #d4855c;
    }
    .top {
      display: flex;
      align-items: center;
      justify-content: space-between;
    }
    .brand {
      display: flex;
      align-items: center;
      gap: 18px;
    }
    .logo {
      width: 64px;
      height: 64px;
      border-radius: 16px;
      overflow: hidden;
      box-shadow: 0 10px 28px rgba(212, 133, 92, 0.28);
    }
    .logo svg { width: 100%; height: 100%; display: block; }
    .brand-text {
      display: flex;
      flex-direction: column;
      gap: 4px;
    }
    .brand-name {
      font-size: 30px;
      font-weight: 800;
      letter-spacing: -0.025em;
      color: #ffffff;
    }
    .brand-sub {
      font-size: 16px;
      font-weight: 700;
      letter-spacing: 0.08em;
      text-transform: uppercase;
      color: #d4855c;
    }
    .url-pill {
      font-family: ui-monospace, 'JetBrains Mono', monospace;
      font-size: 20px;
      color: #d4855c;
      background: #221915;
      border: 1px solid rgba(212, 133, 92, 0.55);
      padding: 10px 20px;
      border-radius: 999px;
    }
    .main {
      display: flex;
      flex-direction: column;
      gap: 20px;
      max-width: 980px;
    }
    h1 {
      font-size: 62px;
      font-weight: 800;
      line-height: 1.08;
      letter-spacing: -0.03em;
      color: #ffffff;
    }
    .accent { color: #d4855c; }
    .lead {
      font-size: 26px;
      line-height: 1.42;
      color: #b4b4be;
      max-width: 880px;
    }
    .points {
      display: grid;
      grid-template-columns: repeat(3, 1fr);
      gap: 18px;
      padding-top: 22px;
      border-top: 1px solid #27272f;
    }
    .point {
      background: #1b1b20;
      border: 1px solid #2b2b34;
      border-radius: 14px;
      padding: 18px 20px;
      display: flex;
      flex-direction: column;
      gap: 6px;
    }
    .point strong {
      font-size: 19px;
      color: #ffffff;
      font-weight: 700;
    }
    .point span {
      font-size: 16px;
      color: #a1a1aa;
      line-height: 1.35;
    }
  </style>
</head>
<body>
  <div class="glow"></div>
  <div class="frame">
    <div class="top">
      <div class="brand">
        <div class="logo">${tapinSvg}</div>
        <div class="brand-text">
          <span class="brand-name">TapIn</span>
          <span class="brand-sub">O sinal que você pediu</span>
        </div>
      </div>
      <div class="url-pill">victorhugo.info/tapin</div>
    </div>
    <div class="main">
      <h1>Seu comércio no celular do cliente, <span class="accent">sem taxa de app.</span></h1>
      <p class="lead">Catálogo digital com QR Code no balcão e avisos diretos quando sai novidade.</p>
    </div>
    <div class="points">
      <div class="point">
        <strong>QR Code no balcão</strong>
        <span>Abre em segundos, sem cadastro</span>
      </div>
      <div class="point">
        <strong>Aviso na hora certa</strong>
        <span>Pão quente, promoção ou reposição</span>
      </div>
      <div class="point">
        <strong>Zero comissão</strong>
        <span>Direto entre sua loja e o cliente</span>
      </div>
    </div>
  </div>
</body>
</html>`

function findBrowserExecutable() {
  const candidates = [
    process.env.PUPPETEER_EXECUTABLE_PATH,
    '/usr/bin/chromium',
    '/usr/bin/chromium-browser',
    '/usr/bin/google-chrome',
    '/usr/bin/google-chrome-stable',
  ].filter(Boolean)
  for (const p of candidates) {
    if (fs.existsSync(p)) return p
  }
  return undefined
}

const browser = await puppeteer.launch({
  headless: true,
  executablePath: findBrowserExecutable(),
  args: ['--no-sandbox', '--disable-setuid-sandbox'],
})

try {
  const page = await browser.newPage()
  await page.setViewport({ width: 1200, height: 630, deviceScaleFactor: 1 })

  await page.setContent(portfolioHTML, { waitUntil: 'load' })
  await page.screenshot({ path: path.join(publicDir, 'og-image.png') })

  await page.setContent(tapinHTML, { waitUntil: 'load' })
  await page.screenshot({ path: path.join(publicDir, 'og-tapin.png') })

  console.log('generate-og: public/og-image.png e public/og-tapin.png atualizados')
} finally {
  await browser.close()
}
