// A short notification chime, synthesised with the Web Audio API so the app
// ships no audio asset. Used to alert a host when a guest enters the lobby.

let audioContext: AudioContext | null = null

/** ctx lazily builds the shared AudioContext. Browsers disallow creating one
 *  before a user gesture, so construction is deferred to first playback. */
function ctx(): AudioContext | null {
  if (audioContext) return audioContext
  const Ctor =
    window.AudioContext ??
    (window as unknown as { webkitAudioContext?: typeof AudioContext }).webkitAudioContext
  if (!Ctor) return null
  audioContext = new Ctor()
  return audioContext
}

/** tone plays one sine note, ramped at both ends to avoid an audible click. */
function tone(context: AudioContext, frequency: number, startAt: number, duration: number) {
  const osc = context.createOscillator()
  const gain = context.createGain()
  osc.type = 'sine'
  osc.frequency.value = frequency
  osc.connect(gain)
  gain.connect(context.destination)

  const peak = 0.18
  gain.gain.setValueAtTime(0, startAt)
  gain.gain.linearRampToValueAtTime(peak, startAt + 0.02)
  gain.gain.linearRampToValueAtTime(0, startAt + duration)
  osc.start(startAt)
  osc.stop(startAt + duration)
}

/** playChime sounds a brief rising two-note alert. It is best-effort: any
 *  failure (no Web Audio support, autoplay blocked) is swallowed so it can
 *  never break the caller. */
export function playChime(): void {
  try {
    const context = ctx()
    if (!context) return
    if (context.state === 'suspended') void context.resume()
    const now = context.currentTime
    tone(context, 660, now, 0.16)
    tone(context, 880, now + 0.16, 0.22)
  } catch {
    /* audio is a nice-to-have — never let it surface as an error */
  }
}
