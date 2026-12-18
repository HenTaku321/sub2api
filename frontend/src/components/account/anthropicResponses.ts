export const hostedToolTypes = ['web_search', 'image_generation', 'file_search', 'code_interpreter'] as const
export type HostedToolType = (typeof hostedToolTypes)[number]

export function readAnthropicResponses(extra?: Record<string, unknown>) {
  const tools = extra?.anthropic_responses_remove_tools
  return {
    removeTools: hostedToolTypes.filter(tool => Array.isArray(tools) && tools.includes(tool)),
    preserveThinkingSignatures: extra?.anthropic_responses_preserve_thinking_signatures === true
  }
}

export function writeAnthropicResponses(
  extra: Record<string, unknown>,
  settings: ReturnType<typeof readAnthropicResponses>
) {
  if (settings.removeTools.length) {
    extra.anthropic_responses_remove_tools = [...settings.removeTools]
  } else {
    delete extra.anthropic_responses_remove_tools
  }
  if (settings.preserveThinkingSignatures) {
    extra.anthropic_responses_preserve_thinking_signatures = true
  } else {
    delete extra.anthropic_responses_preserve_thinking_signatures
  }
}
