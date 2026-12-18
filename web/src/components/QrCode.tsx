// QR code of the address, rendered as SVG rectangles (no innerHTML).
// Loaded on demand so the encoder is not part of the main bundle.

import { encode } from 'uqr'

export default function QrCode({ value, className = 'size-40' }: { value: string; className?: string }) {
  const { data, size } = encode(value, { ecc: 'M', border: 2 })
  const cells: string[] = []
  data.forEach((row, y) =>
    row.forEach((on, x) => {
      if (on) cells.push(`M${x} ${y}h1v1h-1z`)
    }),
  )
  return (
    <svg viewBox={`0 0 ${size} ${size}`} className={className} role="img" aria-label={`QR code for ${value}`} shapeRendering="crispEdges">
      <rect width={size} height={size} fill="#fff" />
      <path d={cells.join('')} fill="#18132b" />
    </svg>
  )
}
