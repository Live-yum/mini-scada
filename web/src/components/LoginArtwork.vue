<template>
  <!-- Inline version of assets/monitoring.svg so the illustration inherits the palette, never a scene drawing. -->
  <svg aria-hidden="true" focusable="false" viewBox="0 0 800 560" fill="none">
   <defs><pattern id="login-dots" width="24" height="24" patternUnits="userSpaceOnUse"><circle cx="12" cy="12" r="1.3" fill="var(--ui-shine)" opacity=".34"/></pattern></defs>
   <rect width="800" height="560" fill="url(#login-dots)"/>
   <g stroke="var(--ui-shine)" stroke-width="4" stroke-linejoin="round">
   <rect x="82" y="74" width="636" height="400" class="frame" rx="24" fill="var(--c-top)"/><path d="M82 138H718M122 360h550M122 230h550M122 295h550" opacity=".28"/>
   <path d="M124 328l75-43 55 14 53-99 71 130 72-65 52 8 68-81 56 44 48-24" stroke="var(--ui-signal)" stroke-width="7"/>
   <path d="M125 417h109m52 0h109m52 0h109M370 474v40m60-40v40m-110 0h160" stroke-width="9" stroke-linecap="round"/>
   <circle cx="130" cy="106" r="6" fill="var(--ui-signal)"/><circle cx="158" cy="106" r="6"/><circle cx="186" cy="106" r="6"/>
   </g>
  </svg>
</template>

<style scoped>
svg { width: 100%; max-height: 100%; }
.frame { rx: calc(var(--radius-lg) * 2); }
</style>
