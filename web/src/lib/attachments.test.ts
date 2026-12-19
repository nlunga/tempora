import { describe, expect, it } from 'vitest'
import { canRunCode } from './attachments'

describe('canRunCode', () => {
  it('flags programs, scripts, macro documents and disk images by final extension', () => {
    for (const f of ['setup.exe', 'invoice.pdf.exe', 'run.BAT', 'x.ps1', 'report.docm', 'page.html', 'logo.svg', 'disk.iso', 'app.apk', 'tool.jar', 'trailing.exe ']) {
      expect(canRunCode(f), f).toBe(true)
    }
  })
  it('does not flag ordinary documents and media', () => {
    for (const f of ['report.pdf', 'photo.jpg', 'notes.txt', 'data.csv', 'sheet.xlsx', 'archive.zip', 'exe', 'README', 'exe.pdf']) {
      expect(canRunCode(f), f).toBe(false)
    }
  })
})
