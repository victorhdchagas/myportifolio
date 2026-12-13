// src/tests/organisms/About.test.ts
import { render, screen } from '@testing-library/astro'
import About from '../../components/organisms/About.astro'

describe('About', () => {
  it('renders how I work and daily tools sections', async () => {
    await render(<About />)
    expect(screen.getByText('Como eu trabalho')).toBeTruthy()
    expect(screen.getByText('Ferramentas do dia a dia')).toBeTruthy()
  })
})
