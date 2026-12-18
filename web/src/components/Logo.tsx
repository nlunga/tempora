// The Tempora mark: an envelope flap that is also the top of an hourglass
// and the letter T, on a violet-to-turquoise tile.

import { useId } from 'react'

export function LogoMark({ className = 'size-8' }: { className?: string }) {
  const id = useId()
  return (
    <svg viewBox="0 0 32 32" className={className} aria-hidden>
      <defs>
        <linearGradient id={`${id}-g`} x1="4" y1="2" x2="28" y2="30" gradientUnits="userSpaceOnUse">
          <stop stopColor="oklch(0.55 0.24 290)" />
          <stop offset="1" stopColor="oklch(0.72 0.13 205)" />
        </linearGradient>
      </defs>
      <rect width="32" height="32" rx="9" fill={`url(#${id}-g)`} />
      <path
        d="M9.5 10.5h13L16 15.75zM16 15.75V23"
        fill="none"
        stroke="#fff"
        strokeWidth="2.4"
        strokeLinecap="round"
        strokeLinejoin="round"
      />
      <circle cx="16" cy="23.4" r="1.6" fill="#fff" opacity="0.55" />
    </svg>
  )
}

export function Logo({ className = '' }: { className?: string }) {
  return (
    <span className={`inline-flex items-center gap-2.5 ${className}`}>
      <LogoMark />
      <span className="text-[1.15rem] font-semibold tracking-tight text-fg">Tempora</span>
    </span>
  )
}
