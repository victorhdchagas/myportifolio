// src/tests/organisms/Hero.test.ts
import { render, screen } from '@testing-library/astro'
import Hero from '../../components/organisms/Hero.astro'

describe('Hero', () => {
  it('renders Victor Hugo title and actions', async () => {
    await render(<Hero />)
    expect(screen.getByText('Victor Hugo')).toBeTruthy()
    expect(screen.getByText('Falar comigo')).toBeTruthy()
  })
})
