;(function () {
  try {
    var theme = localStorage.getItem('piper-theme')
    if (theme === 'light' || theme === 'dark') {
      document.querySelector('meta[name="color-scheme"]').content = theme
    }
  } catch {
    // Storage is blocked: follow the system.
  }
})()
