// Set the theme before the first paint, then load the app.
try{const t=localStorage.getItem('device-share-theme');document.documentElement.dataset.theme=t==='light'||t==='dark'?t:'system'}catch{/* unavailable in this WebView */}
void import('./home');

export {};
