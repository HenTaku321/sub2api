// Mirror accountNameSearch in account_repo.go when patching a row in place.
export function matchesAccountName(name: string, search: string): boolean {
  const query = search.trim().toLowerCase()
  if (!query) return true
  const normalized = name.toLowerCase()
  return query.split(/[,，]/).some(group => {
    const words = group.trim().split(/\s+/)
    return !!words[0] && words.every(word => normalized.includes(word))
  })
}
