/**
 * artifactIcon: emoji que representa um artefato pela extensão do arquivo.
 *
 * Mapa único (antes duplicado em ChatView.tsx e ArtifactViewerModal.tsx).
 * Pastas NÃO passam por aqui: os consumidores renderizam FolderIcon quando
 * `artifact.isDir` é verdadeiro.
 */
export function artifactIcon(name: string): string {
  const ext = name.split('.').pop()?.toLowerCase() || ''
  if (['png', 'jpg', 'jpeg', 'webp', 'gif', 'bmp', 'svg'].includes(ext)) return '🖼️'
  if (ext === 'pdf') return '📕'
  if (['xls', 'xlsx', 'csv', 'ods'].includes(ext)) return '📊'
  if (['doc', 'docx', 'odt', 'rtf'].includes(ext)) return '📝'
  if (['mp4', 'avi', 'mkv', 'mov', 'webm'].includes(ext)) return '🎬'
  if (['mp3', 'wav', 'ogg', 'flac'].includes(ext)) return '🎵'
  if (['zip', '7z', 'tar', 'gz', 'rar'].includes(ext)) return '🗜️'
  if (['json', 'xml', 'yaml', 'yml', 'toml'].includes(ext)) return '⚙️'
  if (['py', 'js', 'ts', 'go', 'rs', 'java', 'c', 'cpp', 'h', 'sh', 'html', 'css', 'sql'].includes(ext)) return '💻'
  if (['md', 'txt', 'log', 'ini', 'conf'].includes(ext)) return '📄'
  return '📄'
}
