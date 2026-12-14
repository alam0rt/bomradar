'use strict';
// Loaded before the page is drawn, so that a dark one does not start white.
document.documentElement.classList.toggle('dark', localStorage.getItem('dark') === '1');
