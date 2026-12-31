export const TRANSLATION_MAX_CHARS = 5000

export function isTranslationPlatform(platform: string): platform is 'google' | 'deepl' {
  return platform === 'google' || platform === 'deepl'
}

export function loadTranslationForm(platform: string, credentials?: Record<string, unknown>) {
  const targets = Object.entries(credentials?.translation_targets ?? {}).map(([model, lang]) => ({
    model, lang: String(lang)
  }))
  if (!targets.length) {
    targets.push({ model: platform + '-zh', lang: platform === 'deepl' ? 'ZH-HANS' : 'zh-CN' })
  }
  const maxChars = credentials?.translation_max_chars
  return {
    targets, plan: credentials?.deepl_plan === 'pro' ? 'pro' : 'free', key: '',
    maxChars: typeof maxChars === 'number' ? maxChars : TRANSLATION_MAX_CHARS
  }
}

export type TranslationForm = ReturnType<typeof loadTranslationForm>

export function translationCredentials(platform: string, form: TranslationForm, editing = false) {
  if (!Number.isInteger(form.maxChars) || form.maxChars < 1 || form.maxChars > TRANSLATION_MAX_CHARS) return null
  const targets = new Map<string, string>()
  for (const row of form.targets) {
    const model = row.model.trim()
    const lang = row.lang.trim()
    if (!/^[a-z0-9][a-z0-9._/-]{0,99}$/i.test(model) || !/^[a-z]{2,3}(-[a-z]{2,4}){0,2}$/i.test(lang) || targets.has(model)) return null
    targets.set(model, lang)
  }
  if (!targets.size || targets.size > 100) return null
  const credentials: Record<string, unknown> = {
    translation_targets: Object.fromEntries(targets),
    translation_max_chars: form.maxChars
  }
  if (platform === 'deepl') {
    const key = form.key.trim()
    if (!key && !editing) return null
    if (key) credentials.api_key = key
    credentials.deepl_plan = form.plan
  }
  return credentials
}
