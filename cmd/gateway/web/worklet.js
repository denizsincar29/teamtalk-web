// Всё в одном файле, чтобы не плодить процессоры.
class PCMProcessor extends AudioWorkletProcessor {
  constructor() {
    super();
    this.queue = [];
    this.offset = 0;
    this.capturing = false;
    this.buf = new Float32Array(960); // 20 мс при 48 кГц
    this.fill = 0;
    this.port.onmessage = (e) => {
      const m = e.data;
      if (m.type === 'play') {
        this.queue.push(m.data);
        if (this.queue.length > 50) this.queue.shift();
      } else if (m.type === 'capture') {
        this.capturing = !!m.on;
        if (!this.capturing) {
          this.fill = 0;
        }
      }
    };
  }

  process(inputs, outputs) {
    const out = outputs[0][0];
    // воспроизведение: вычитываем очередь Float32
    if (out) {
      let i = 0;
      while (i < out.length) {
        if (!this.queue.length) {
          out.fill(0, i);
          break;
        }
        const cur = this.queue[0];
        const n = Math.min(cur.length - this.offset, out.length - i);
        out.set(cur.subarray(this.offset, this.offset + n), i);
        i += n;
        this.offset += n;
        if (this.offset >= cur.length) {
          this.queue.shift();
          this.offset = 0;
        }
      }
    }

    // запись: копим 960 сэмплов и отдаём Int16
    const input = inputs[0] && inputs[0][0];
    if (this.capturing && input) {
      for (let k = 0; k < input.length; k++) {
        this.buf[this.fill++] = input[k];
        if (this.fill === this.buf.length) {
          const pcm = new Int16Array(this.buf.length);
          for (let j = 0; j < this.buf.length; j++) {
            const s = Math.max(-1, Math.min(1, this.buf[j]));
            pcm[j] = s < 0 ? s * 0x8000 : s * 0x7fff;
          }
          this.port.postMessage({ type: 'pcm', data: pcm.buffer }, [pcm.buffer]);
          this.fill = 0;
        }
      }
    }
    return true;
  }
}

registerProcessor('pcm', PCMProcessor);
