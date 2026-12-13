/// <reference path="../.astro/types.d.ts" />

declare module 'toastify-js' {
  interface ToastifyOptions {
    text?: string
    duration?: number
    gravity?: 'top' | 'bottom'
    position?: 'left' | 'center' | 'right'
    backgroundColor?: string
    stopOnFocus?: boolean
    [key: string]: unknown
  }

  function Toastify(options: ToastifyOptions): {
    showToast(): void
    hideToast(): void
  }

  export default Toastify
}
