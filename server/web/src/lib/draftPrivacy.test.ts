import { describe, expect, it } from 'vitest'
import { containsCredentialMaterial } from './draftPrivacy'

describe('local draft privacy', () => {
  it.each([
    '{"access_token":"example"}',
    '<RECIPES><API_KEY>example</API_KEY></RECIPES>',
    'Use https://name:password@example.test/ for testing.',
    'Authorization: Basic ZmFrZQ==',
    '/recipes/new?name=Authorization%3A+Bearer+sample-token',
    '/recipes/new?name=%7B%22api_key%22%3A%22demo%22%7D',
    'Bearer fake-example',
    'sk-example-of-a-key',
    [{ program: { clientSecret: 'test-value' } }],
    '-----BEGIN PRIVATE KEY-----',
  ])('excludes credential material in editable text or nested records', (input) => {
    expect(containsCredentialMaterial(input)).toBe(true)
  })

  it.each([
    'Assess a basic porter',
    'What is an API key?',
    { recipe: { tags: ['citrus', 'weekend'], ingredients: [{ name: 'Biscuit malt' }] } },
    '<RECIPES><NAME>Home pale</NAME></RECIPES>',
    '{"api_key":""}',
  ])('allows ordinary authoring text and empty credential fields', (input) => {
    expect(containsCredentialMaterial(input)).toBe(false)
  })
})
