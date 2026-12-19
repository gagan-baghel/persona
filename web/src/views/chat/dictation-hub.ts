import { BASE } from "../../lib/base";
import { signSocketURL } from "../../lib/url-sign";
import { joinTranscript, normalizeLanguage } from "./dictation-engine";

export function downsampleToPcm16(input: Float32Array, inputRate: number, outputRate = 16000): Int16Array {
  if (!input.length || inputRate <= 0 || outputRate <= 0) return new Int16Array();
  const output = new Int16Array(Math.floor(input.length * outputRate / inputRate));
  for (let i = 0; i < output.length; i++) {
    const pos = i * inputRate / outputRate, index = Math.floor(pos), fraction = pos - index;
    const sample = Math.max(-1, Math.min(1, input[index] * (1 - fraction) + (input[index + 1] ?? input[index]) * fraction));
    output[i] = sample < 0 ? Math.round(sample * 32768) : Math.round(sample * 32767);
  }
  return output;
}
export function computeRmsLevel(input: Float32Array): number {
  if (!input.length) return 0;
  let sum = 0; for (const value of input) sum += value * value;
  return Math.max(0, Math.min(1, (20 * Math.log10(Math.max(Math.sqrt(sum / input.length), 0.000001)) + 50) / 36));
}
type AudioInput = { stream: MediaStream; start: (callback: (input: Float32Array, rate: number) => void) => Promise<void>; close: () => void };
type Callbacks = { ready: () => void; text: (text: string) => void; level: (level: number) => void; error: (code: string) => void; done: () => void };
type Options = { createSocket?: () => WebSocket; openAudio?: () => Promise<AudioInput> };
function audioError(error: unknown): string {
  const name = (error as { name?: string })?.name;
  return name === "NotAllowedError" || name === "SecurityError" ? "not-allowed" : "audio-capture";
}
const worklet = `class PersonaDictation extends AudioWorkletProcessor { process(inputs) { if (inputs[0]?.[0]) this.port.postMessage(inputs[0][0]); return true; } } registerProcessor('persona-dictation', PersonaDictation);`;
async function openMicrophone(): Promise<AudioInput> {
  const stream = await navigator.mediaDevices.getUserMedia({ audio: { channelCount: 1, echoCancellation: true, noiseSuppression: true } });
  let context: AudioContext | undefined, source: MediaStreamAudioSourceNode | undefined, processor: AudioNode | undefined;
  let closed = false;
  const close = () => { closed = true; source?.disconnect(); processor?.disconnect(); stream.getTracks().forEach(track => track.stop()); if (context) void context.close().catch(() => {}); };
  return { stream, close, start: async callback => {
    if (closed) return;
    context = new AudioContext();
    source = context.createMediaStreamSource(stream);
    if (context.audioWorklet && typeof AudioWorkletNode !== "undefined" && typeof URL.createObjectURL === "function") {
      let url = "";
      try {
        url = URL.createObjectURL(new Blob([worklet], { type: "text/javascript" }));
        await context.audioWorklet.addModule(url);
        if (closed) return;
        const node = new AudioWorkletNode(context, "persona-dictation");
        node.port.onmessage = event => callback(event.data as Float32Array, context!.sampleRate);
        processor = node;
      } catch { /* Some browsers expose worklets but disallow blob modules. */ }
      finally { if (url) URL.revokeObjectURL(url); }
    }
    if (closed) return;
    if (!processor) {
      const node = context.createScriptProcessor(4096, 1, 1);
      node.onaudioprocess = event => callback(event.inputBuffer.getChannelData(0), context!.sampleRate);
      processor = node;
    }
    source.connect(processor); processor.connect(context.destination);
    await context.resume();
  } };
}
function socketURL(): string { return `${location.protocol === "https:" ? "wss:" : "ws:"}//${location.host}${BASE}/api/v1/assistant/dictation`; }
export class HubDictationSession {
  private audio?: AudioInput;
  private socket?: WebSocket;
  private timer?: ReturnType<typeof setTimeout>;
  private closed = false;
  private stopping = false;
  private committed = "";
  private interim = "";
  private samples: number[] = [];
  private sampleRate = 0;
  constructor(private readonly callbacks: Callbacks, private readonly options: Options = {}) {}
  async start(): Promise<void> {
    try {
      const audio = await (this.options.openAudio ?? openMicrophone)();
      if (this.closed) { audio.close(); return; }
      this.audio = audio;
      let ws: WebSocket;
      if (this.options.createSocket) {
        ws = this.options.createSocket();
      } else {
        const signed = await signSocketURL(socketURL());
        if (this.closed) return;
        if (!signed) { this.fail("unavailable"); return; }
        ws = new WebSocket(signed);
      }
      this.socket = ws;
      this.timer = setTimeout(() => this.fail("unavailable"), 8000);
      ws.onopen = () => ws.send(JSON.stringify({ type: "start", lang: normalizeLanguage(document.documentElement.lang) }));
      ws.onerror = () => this.fail("network");
      ws.onclose = () => { if (!this.closed) { if (this.stopping) this.finish(); else this.fail("network"); } };
      ws.onmessage = event => {
        let msg: { type?: string; text?: string; code?: string };
        try { msg = JSON.parse(String(event.data)); } catch { this.fail("unavailable"); return; }
        if (msg.type === "ready") {
          if (this.timer) clearTimeout(this.timer); this.timer = undefined;
          void audio.start((input, rate) => this.sample(input, rate)).then(() => { if (!this.closed && !this.stopping) this.callbacks.ready(); }).catch(error => { if (!this.stopping) this.fail(audioError(error)); });
        } else if (msg.type === "interim") { this.interim = msg.text ?? ""; this.publish(); }
        else if (msg.type === "sentence" && msg.text) { this.committed = joinTranscript(this.committed, msg.text); this.interim = ""; this.publish(); }
        else if (msg.type === "done") this.finish();
        else if (msg.type === "error") this.fail(msg.code ?? "unavailable");
      };
    } catch (error) {
      this.fail(this.audio ? "unavailable" : audioError(error));
    }
  }
  private sample(input: Float32Array, rate: number) {
    if (this.closed || this.stopping || !this.socket || this.socket.readyState !== WebSocket.OPEN) return;
    this.callbacks.level(computeRmsLevel(input));
    if (this.sampleRate !== rate) { this.samples = []; this.sampleRate = rate; }
    this.samples.push(...input);
    const chunk = Math.round(rate / 10);
    while (this.samples.length >= chunk) {
      const data = downsampleToPcm16(Float32Array.from(this.samples.splice(0, chunk)), rate), bytes = new ArrayBuffer(data.length * 2), view = new DataView(bytes);
      data.forEach((sample, i) => view.setInt16(i * 2, sample, true));
      this.socket.send(bytes);
    }
  }
  private publish() { this.callbacks.text(joinTranscript(this.committed, this.interim)); }
  stop() {
    if (this.closed || this.stopping) return;
    this.stopping = true; this.audio?.close(); this.audio = undefined;
    if (this.timer) clearTimeout(this.timer);
    if (this.socket?.readyState === WebSocket.OPEN) { this.socket.send(JSON.stringify({ type: "stop" })); this.timer = setTimeout(() => this.finish(), 2500); }
    else this.finish();
  }
  cancel() { if (!this.closed && this.socket?.readyState === WebSocket.OPEN) this.socket.send(JSON.stringify({ type: "cancel" })); this.cleanup(); }
  dispose() { this.cancel(); }
  private fail(code: string) { if (this.closed) return; this.cleanup(); this.callbacks.error(code); }
  private finish() { if (this.closed) return; this.publish(); this.cleanup(); this.callbacks.done(); }
  private cleanup() { this.closed = true; this.samples = []; if (this.timer) clearTimeout(this.timer); this.audio?.close(); this.audio = undefined; if (this.socket) { this.socket.onclose = this.socket.onerror = this.socket.onmessage = this.socket.onopen = null; this.socket.close(); this.socket = undefined; } }
}
