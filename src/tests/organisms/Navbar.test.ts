// src/tests/organisms/Navbar.test.ts
import { render, screen } from '@testing-library/astro'
import Navbar from '../../components/organisms/Navbar.astro'

describe('Navbar', () => {
  it('renders brand and Portuguese navigation links', async () => {
    await render(<Navbar />)
    expect(screen.getByText('Victor Hugo')).toBeTruthy()
    expect(screen.getByText('Início')).toBeTruthy()
    expect(screen.getByText('Projetos')).toBeTruthy()
    expect(screen.getByText('Notas')).toBeTruthy()
    expect(screen.getByText('Sobre')).toBeTruthy()
    expect(screen.getByText('Contato')).toBeTruthy()
  })
})
