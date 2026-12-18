// Applies the saved theme before the first paint (avoids a light flash for
// dark-mode users). Kept as a tiny external file because the Content
// Security Policy forbids inline scripts.
;(function () {
  var pref = null
  try {
    pref = localStorage.getItem('tempora-theme')
  } catch {
    /* storage unavailable */
  }
  var dark = pref === 'dark' || (pref !== 'light' && window.matchMedia && window.matchMedia('(prefers-color-scheme: dark)').matches)
  if (dark) document.documentElement.classList.add('dark')
})()
