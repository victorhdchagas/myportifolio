// src/tests/organisms/Projects.test.ts
import { render, screen } from '@testing-library/astro'
import Projects from '../../components/organisms/Projects.astro'

describe('Projects', () => {
  it('renders featured Publiquei and Portuguese details links', async () => {
    await render(<Projects />)
    expect(screen.getByText('Em destaque')).toBeTruthy()
    expect(screen.getByText('Publiquei')).toBeTruthy()
    expect(screen.getAllByText('Ver detalhes →').length).toBeGreaterThan(0)
  })
})
