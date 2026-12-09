export function canManageDomainSettings(role: string | null | undefined): boolean {
  return role === 'admin' || role === 'owner'
}

export function canEditDomainContent(role: string | null | undefined): boolean {
  return canManageDomainSettings(role) || role === 'editor'
}
