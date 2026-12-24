// The home screen and the old full view each bring their own styles, so only
// one of them is ever loaded. Switching between them reloads the page.
try{const t=localStorage.getItem('device-share-theme');document.documentElement.dataset.theme=t==='light'||t==='dark'?t:'system'}catch{/* unavailable in this WebView */}
if(location.hash==='#advanced')void import('./advanced');
else void import('./home');

export {};
