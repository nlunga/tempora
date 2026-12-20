// Attachments come from unknown senders and are not virus-scanned. Files
// that can run code when opened are flagged in the viewer.

const RUNNABLE = new Set([
  // Windows programs, scripts and shortcuts
  'exe', 'scr', 'com', 'pif', 'bat', 'cmd', 'msi', 'msp', 'cpl', 'dll', 'ps1', 'psm1', 'vbs', 'vbe', 'js', 'jse',
  'wsf', 'wsh', 'hta', 'lnk', 'reg', 'inf', 'scf', 'url', 'appx', 'msix', 'appinstaller',
  // Disk images and installers that mount or install software
  'iso', 'img', 'vhd', 'vhdx', 'dmg', 'pkg', 'mpkg', 'app', 'apk', 'xapk', 'deb', 'rpm',
  // Cross-platform code
  'jar', 'sh', 'bash', 'command', 'py', 'pyw', 'pl', 'rb', 'php',
  // Office documents with macros, and web documents that run scripts when opened locally
  'docm', 'dotm', 'xlsm', 'xltm', 'xlam', 'pptm', 'potm', 'ppam', 'sldm', 'html', 'htm', 'xhtml', 'svg', 'mht', 'mhtml',
])

/** Whether a file can run code when opened (by its final extension). */
export function canRunCode(filename: string): boolean {
  const dot = filename.lastIndexOf('.')
  if (dot < 0) return false
  return RUNNABLE.has(filename.slice(dot + 1).trim().toLowerCase())
}
