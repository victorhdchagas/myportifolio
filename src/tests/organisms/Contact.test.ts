// src/tests/organisms/Contact.test.ts
import { render, screen } from '@testing-library/astro'
import Contact from '../../components/organisms/Contact.astro'

describe('Contact', () => {
  it('renders the contact section with links only (no form)', async () => {
    await render(<Contact />)
    expect(screen.getByText('Vamos conversar')).toBeTruthy()
    expect(document.querySelector('form')).toBeNull()
  })

  it('never prints the WhatsApp number in the HTML', async () => {
    await render(<Contact />)
    const html = document.body.innerHTML
    expect(html).not.toContain('wa.me')
    expect(html).not.toContain('99563')
    // é um botão (o link só chega depois do clique), não um <a> com número
    const btn = screen.getByText('WhatsApp').closest('button')
    expect(btn).toBeTruthy()
    expect(document.querySelector('a[href*="whatsapp"]')).toBeNull()
  })

  it('renders email, LinkedIn and GitHub links', async () => {
    await render(<Contact />)
    expect(screen.getByText('victorhdchagas@live.com')).toBeTruthy()
    expect(screen.getByText('linkedin.com/in/victorhdchagas')).toBeTruthy()
    expect(screen.getByText('github.com/victorhdchagas')).toBeTruthy()
  })

  it('renders the Nostr link when a key is present', async () => {
    await render(<Contact />)
    const nostr = screen.getByText('Nostr')
    expect(nostr).toBeTruthy()
  })
})
