declare module "@novnc/novnc" {
  const RFB: new (target: HTMLElement | null, url: string, options?: Record<string, unknown>) => any
  export default RFB
}
