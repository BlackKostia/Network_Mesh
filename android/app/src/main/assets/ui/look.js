'use strict';
// Light or dark. The app says it in the address, see Theme.kt, and opens the
// page anew when that changes.
const LOOK = new URLSearchParams(location.search);
document.documentElement.dataset.theme = LOOK.get('dark') === 'true' ? 'dark' : 'light';
