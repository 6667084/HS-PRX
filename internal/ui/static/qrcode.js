// Minimal ISO/IEC 18004 QR Code encoder (Byte mode, ECC Level M, Versions 1..20)
// Zero external dependencies; renders crisp SVG with quiet zone for offline node sharing.
(function (global) {
  'use strict';

  // GF(256) tables with primitive polynomial x^8 + x^4 + x^3 + x^2 + 1 (0x11d)
  const EXP = new Uint8Array(512);
  const LOG = new Uint8Array(256);
  (function initGF() {
    let x = 1;
    for (let i = 0; i < 255; i++) {
      EXP[i] = x;
      LOG[x] = i;
      x <<= 1;
      if (x & 0x100) x ^= 0x11d;
    }
    for (let i = 255; i < 512; i++) EXP[i] = EXP[i - 255];
  })();

  function gfMul(a, b) {
    if (a === 0 || b === 0) return 0;
    return EXP[LOG[a] + LOG[b]];
  }

  function rsGeneratorPoly(ecLen) {
    let poly = [1];
    for (let i = 0; i < ecLen; i++) {
      const next = new Array(poly.length + 1).fill(0);
      const factor = EXP[i];
      for (let j = 0; j < poly.length; j++) {
        next[j] ^= poly[j];
        next[j + 1] ^= gfMul(poly[j], factor);
      }
      poly = next;
    }
    return poly;
  }

  function rsEncode(data, ecLen) {
    const gen = rsGeneratorPoly(ecLen);
    const res = new Uint8Array(ecLen);
    for (let i = 0; i < data.length; i++) {
      const factor = data[i] ^ res[0];
      for (let j = 0; j < ecLen - 1; j++) res[j] = res[j + 1];
      res[ecLen - 1] = 0;
      if (factor !== 0) {
        for (let j = 0; j < ecLen; j++) {
          res[j] ^= gfMul(gen[j + 1], factor);
        }
      }
    }
    return res;
  }

  // ECC Level M block specs for Versions 1..20:
  // [ecCodewordsPerBlock, group1Blocks, group1DataCW, group2Blocks, group2DataCW]
  // Source: ISO/IEC 18004 Table 9 (Error Correction Level M)
  const LEVEL_M_SPECS = [
    null,
    [10, 1, 16, 0, 0],     // V1  (21x21)  14 bytes
    [16, 1, 28, 0, 0],     // V2  (25x25)  26 bytes
    [26, 1, 44, 0, 0],     // V3  (29x29)  42 bytes
    [18, 2, 32, 0, 0],     // V4  (33x33)  62 bytes
    [24, 2, 43, 0, 0],     // V5  (37x37)  84 bytes
    [16, 4, 27, 0, 0],     // V6  (41x41)  106 bytes
    [18, 4, 31, 0, 0],     // V7  (45x45)  122 bytes
    [22, 2, 38, 2, 39],    // V8  (49x49)  152 bytes
    [22, 3, 36, 2, 37],    // V9  (53x53)  180 bytes
    [26, 4, 43, 1, 44],    // V10 (57x57)  213 bytes
    [30, 1, 50, 4, 51],    // V11 (61x61)  251 bytes
    [22, 6, 36, 2, 37],    // V12 (65x65)  287 bytes
    [22, 8, 37, 1, 38],    // V13 (69x69)  331 bytes
    [24, 4, 40, 5, 41],    // V14 (73x73)  362 bytes
    [24, 5, 41, 5, 42],    // V15 (77x77)  412 bytes
    [28, 7, 45, 3, 46],    // V16 (81x81)  450 bytes
    [28, 10, 46, 1, 47],   // V17 (85x85)  504 bytes
    [26, 9, 43, 4, 44],    // V18 (89x89)  560 bytes
    [26, 3, 44, 11, 45],   // V19 (93x93)  624 bytes
    [26, 3, 41, 13, 42]    // V20 (97x97)  666 bytes
  ];

  // Alignment pattern center coordinates for Versions 1..20 (ISO/IEC 18004 Annex E)
  const ALIGN_POS = [
    null,
    [],
    [6, 18],
    [6, 22],
    [6, 26],
    [6, 30],
    [6, 34],
    [6, 22, 38],
    [6, 24, 42],
    [6, 26, 46],
    [6, 28, 50],
    [6, 30, 54],
    [6, 32, 58],
    [6, 34, 62],
    [6, 26, 46, 66],
    [6, 26, 48, 70],
    [6, 26, 50, 74],
    [6, 30, 54, 78],
    [6, 30, 56, 82],
    [6, 30, 58, 86],
    [6, 34, 62, 90]
  ];

  function toUTF8Bytes(str) {
    if (typeof TextEncoder !== 'undefined') {
      return Array.from(new TextEncoder().encode(str));
    }
    const out = [];
    for (let i = 0; i < str.length; i++) {
      let c = str.charCodeAt(i);
      if (c < 0x80) out.push(c);
      else if (c < 0x800) out.push(0xc0 | (c >> 6), 0x80 | (c & 0x3f));
      else if (c >= 0xd800 && c <= 0xdbff && i + 1 < str.length) {
        const c2 = str.charCodeAt(++i);
        const cp = 0x10000 + (((c & 0x3ff) << 10) | (c2 & 0x3ff));
        out.push(0xf0 | (cp >> 18), 0x80 | ((cp >> 12) & 0x3f), 0x80 | ((cp >> 6) & 0x3f), 0x80 | (cp & 0x3f));
      } else {
        out.push(0xe0 | (c >> 12), 0x80 | ((c >> 6) & 0x3f), 0x80 | (c & 0x3f));
      }
    }
    return out;
  }

  function selectVersion(byteLen) {
    for (let v = 1; v < LEVEL_M_SPECS.length; v++) {
      const [, g1b, g1d, g2b, g2d] = LEVEL_M_SPECS[v];
      const totalDataCW = g1b * g1d + g2b * g2d;
      const countBits = v <= 9 ? 8 : 16;
      const neededBits = 4 + countBits + byteLen * 8;
      if (neededBits <= totalDataCW * 8) return v;
    }
    throw new Error('链接内容过长，超出二维码容量上限');
  }

  function buildCodewords(bytes, version) {
    const [ecLen, g1b, g1d, g2b, g2d] = LEVEL_M_SPECS[version];
    const totalDataCW = g1b * g1d + g2b * g2d;
    const totalBits = totalDataCW * 8;

    const bits = [];
    const pushBits = (val, len) => {
      for (let i = len - 1; i >= 0; i--) bits.push((val >>> i) & 1);
    };

    // Byte mode indicator (0100)
    pushBits(0b0100, 4);
    pushBits(bytes.length, version <= 9 ? 8 : 16);
    for (let i = 0; i < bytes.length; i++) pushBits(bytes[i], 8);

    // Terminator (up to 4 zero bits)
    const term = Math.min(4, totalBits - bits.length);
    for (let i = 0; i < term; i++) bits.push(0);
    while (bits.length % 8 !== 0) bits.push(0);

    const dataCW = [];
    for (let i = 0; i < bits.length; i += 8) {
      let b = 0;
      for (let j = 0; j < 8; j++) b = (b << 1) | bits[i + j];
      dataCW.push(b);
    }
    const padBytes = [0xec, 0x11];
    for (let p = 0; dataCW.length < totalDataCW; p++) {
      dataCW.push(padBytes[p & 1]);
    }

    // Split into RS blocks & compute EC codewords
    const blocks = [];
    let off = 0;
    for (let i = 0; i < g1b; i++) {
      const slice = dataCW.slice(off, off + g1d);
      off += g1d;
      blocks.push({ data: slice, ec: rsEncode(slice, ecLen) });
    }
    for (let i = 0; i < g2b; i++) {
      const slice = dataCW.slice(off, off + g2d);
      off += g2d;
      blocks.push({ data: slice, ec: rsEncode(slice, ecLen) });
    }

    // Interleave data codewords, then EC codewords
    const maxDataLen = Math.max(g1d, g2d);
    const out = [];
    for (let i = 0; i < maxDataLen; i++) {
      for (let b = 0; b < blocks.length; b++) {
        if (i < blocks[b].data.length) out.push(blocks[b].data[i]);
      }
    }
    for (let i = 0; i < ecLen; i++) {
      for (let b = 0; b < blocks.length; b++) {
        out.push(blocks[b].ec[i]);
      }
    }
    return out;
  }

  function bchFormat(ecFormatBits, maskPattern) {
    const data = (ecFormatBits << 3) | maskPattern;
    let rem = data;
    for (let i = 0; i < 10; i++) {
      rem = (rem << 1) ^ ((rem >>> 9) * 0x537);
    }
    return ((data << 10) | rem) ^ 0x5412;
  }

  function bchVersion(version) {
    let rem = version;
    for (let i = 0; i < 12; i++) {
      rem = (rem << 1) ^ ((rem >>> 11) * 0x1f25);
    }
    return (version << 12) | rem;
  }

  function maskBit(mask, r, c) {
    switch (mask) {
      case 0: return ((r + c) & 1) === 0;
      case 1: return (r & 1) === 0;
      case 2: return (c % 3) === 0;
      case 3: return ((r + c) % 3) === 0;
      case 4: return (((r >> 1) + Math.floor(c / 3)) & 1) === 0;
      case 5: return ((r * c) & 1) + ((r * c) % 3) === 0;
      case 6: return ((((r * c) & 1) + ((r * c) % 3)) & 1) === 0;
      case 7: return ((((r + c) & 1) + ((r * c) % 3)) & 1) === 0;
      default: return false;
    }
  }

  function calcPenalty(modules, size) {
    let penalty = 0;

    // Rule 1: runs of >= 5 same-color modules in rows and columns
    for (let r = 0; r < size; r++) {
      let runCol = modules[r * size];
      let runLen = 1;
      for (let c = 1; c < size; c++) {
        const v = modules[r * size + c];
        if (v === runCol) {
          runLen++;
          if (runLen === 5) penalty += 3;
          else if (runLen > 5) penalty += 1;
        } else {
          runCol = v;
          runLen = 1;
        }
      }
    }
    for (let c = 0; c < size; c++) {
      let runCol = modules[c];
      let runLen = 1;
      for (let r = 1; r < size; r++) {
        const v = modules[r * size + c];
        if (v === runCol) {
          runLen++;
          if (runLen === 5) penalty += 3;
          else if (runLen > 5) penalty += 1;
        } else {
          runCol = v;
          runLen = 1;
        }
      }
    }

    // Rule 2: 2x2 blocks of same color
    for (let r = 0; r < size - 1; r++) {
      for (let c = 0; c < size - 1; c++) {
        const v = modules[r * size + c];
        if (v === modules[r * size + c + 1] &&
            v === modules[(r + 1) * size + c] &&
            v === modules[(r + 1) * size + c + 1]) {
          penalty += 3;
        }
      }
    }

    // Rule 3: finder-like pattern 10111010000 or 00001011101
    for (let r = 0; r < size; r++) {
      for (let c = 0; c <= size - 11; c++) {
        const i = r * size + c;
        if ((modules[i] && !modules[i + 1] && modules[i + 2] && modules[i + 3] && modules[i + 4] && !modules[i + 5] && modules[i + 6] && !modules[i + 7] && !modules[i + 8] && !modules[i + 9] && !modules[i + 10]) ||
            (!modules[i] && !modules[i + 1] && !modules[i + 2] && !modules[i + 3] && modules[i + 4] && !modules[i + 5] && modules[i + 6] && modules[i + 7] && modules[i + 8] && !modules[i + 9] && modules[i + 10])) {
          penalty += 40;
        }
      }
    }
    for (let c = 0; c < size; c++) {
      for (let r = 0; r <= size - 11; r++) {
        const g = k => modules[(r + k) * size + c];
        if ((g(0) && !g(1) && g(2) && g(3) && g(4) && !g(5) && g(6) && !g(7) && !g(8) && !g(9) && !g(10)) ||
            (!g(0) && !g(1) && !g(2) && !g(3) && g(4) && !g(5) && g(6) && g(7) && g(8) && !g(9) && g(10))) {
          penalty += 40;
        }
      }
    }

    // Rule 4: balance of dark modules
    let dark = 0;
    for (let i = 0; i < modules.length; i++) if (modules[i]) dark++;
    const k = Math.floor(Math.abs(dark * 20 - size * size * 10) / (size * size));
    penalty += k * 10;

    return penalty;
  }

  function encodeQR(text) {
    const bytes = toUTF8Bytes(String(text || ''));
    const version = selectVersion(bytes.length);
    const size = version * 4 + 17;
    const base = new Uint8Array(size * size);
    const isFunc = new Uint8Array(size * size);

    const setFunc = (r, c, dark) => {
      if (r < 0 || r >= size || c < 0 || c >= size) return;
      base[r * size + c] = dark ? 1 : 0;
      isFunc[r * size + c] = 1;
    };

    // Finder patterns + separators
    const drawFinder = (top, left) => {
      for (let dr = -1; dr <= 7; dr++) {
        for (let dc = -1; dc <= 7; dc++) {
          const r = top + dr;
          const c = left + dc;
          if (r < 0 || r >= size || c < 0 || c >= size) continue;
          const dist = Math.max(Math.abs(dr - 3), Math.abs(dc - 3));
          setFunc(r, c, dist !== 2 && dist !== 4);
        }
      }
    };
    drawFinder(0, 0);
    drawFinder(0, size - 7);
    drawFinder(size - 7, 0);

    // Timing patterns
    for (let i = 8; i < size - 8; i++) {
      setFunc(6, i, (i & 1) === 0);
      setFunc(i, 6, (i & 1) === 0);
    }

    // Alignment patterns
    const aligns = ALIGN_POS[version];
    for (let i = 0; i < aligns.length; i++) {
      for (let j = 0; j < aligns.length; j++) {
        const cr = aligns[i];
        const cc = aligns[j];
        if ((cr <= 8 && cc <= 8) || (cr <= 8 && cc >= size - 9) || (cr >= size - 9 && cc <= 8)) {
          continue;
        }
        for (let dr = -2; dr <= 2; dr++) {
          for (let dc = -2; dc <= 2; dc++) {
            const dist = Math.max(Math.abs(dr), Math.abs(dc));
            setFunc(cr + dr, cc + dc, dist !== 1);
          }
        }
      }
    }

    // Reserve format info areas + dark module
    for (let i = 0; i < 9; i++) {
      if (i !== 6) {
        setFunc(8, i, false);
        setFunc(i, 8, false);
      }
    }
    for (let i = 0; i < 8; i++) {
      setFunc(8, size - 1 - i, false);
      setFunc(size - 1 - i, 8, false);
    }
    setFunc(size - 8, 8, true); // Dark module

    // Version info bits for v >= 7
    if (version >= 7) {
      const vBits = bchVersion(version);
      for (let i = 0; i < 18; i++) {
        const bit = ((vBits >>> i) & 1) === 1;
        const a = size - 11 + (i % 3);
        const b = Math.floor(i / 3);
        setFunc(a, b, bit);
        setFunc(b, a, bit);
      }
    }

    // Place data + EC bits in zigzag columns right-to-left
    const codewords = buildCodewords(bytes, version);
    let bitIdx = 0;
    const totalBitLen = codewords.length * 8;
    for (let right = size - 1; right >= 1; right -= 2) {
      if (right === 6) right = 5;
      const upward = (((right + 1) & 2) === 0);
      for (let vert = 0; vert < size; vert++) {
        const r = upward ? (size - 1 - vert) : vert;
        for (let j = 0; j < 2; j++) {
          const c = right - j;
          if (isFunc[r * size + c]) continue;
          let dark = false;
          if (bitIdx < totalBitLen) {
            dark = ((codewords[bitIdx >>> 3] >>> (7 - (bitIdx & 7))) & 1) === 1;
            bitIdx++;
          }
          base[r * size + c] = dark ? 1 : 0;
        }
      }
    }

    // Evaluate all 8 mask patterns and pick lowest penalty
    let bestModules = null;
    let bestPenalty = Infinity;
    for (let mask = 0; mask < 8; mask++) {
      const cand = new Uint8Array(base);
      for (let r = 0; r < size; r++) {
        for (let c = 0; c < size; c++) {
          if (!isFunc[r * size + c] && maskBit(mask, r, c)) {
            cand[r * size + c] ^= 1;
          }
        }
      }
      // Write format info (ECC Level M = 00)
      const fmt = bchFormat(0b00, mask);
      for (let i = 0; i <= 5; i++) cand[i * size + 8] = (fmt >>> i) & 1;
      cand[7 * size + 8] = (fmt >>> 6) & 1;
      cand[8 * size + 8] = (fmt >>> 7) & 1;
      cand[8 * size + 7] = (fmt >>> 8) & 1;
      for (let i = 9; i < 15; i++) cand[8 * size + (14 - i)] = (fmt >>> i) & 1;

      for (let i = 0; i < 8; i++) cand[8 * size + (size - 1 - i)] = (fmt >>> i) & 1;
      for (let i = 8; i < 15; i++) cand[(size - 15 + i) * size + 8] = (fmt >>> i) & 1;

      const pen = calcPenalty(cand, size);
      if (pen < bestPenalty) {
        bestPenalty = pen;
        bestModules = cand;
      }
    }

    return { size, version, modules: bestModules };
  }

  function renderQRSvg(text, options) {
    const opts = options || {};
    const margin = typeof opts.margin === 'number' ? opts.margin : 4;
    const qr = encodeQR(text);
    const dim = qr.size + margin * 2;
    const parts = [];
    for (let r = 0; r < qr.size; r++) {
      let runStart = -1;
      for (let c = 0; c <= qr.size; c++) {
        const dark = c < qr.size && qr.modules[r * qr.size + c] === 1;
        if (dark && runStart < 0) {
          runStart = c;
        } else if (!dark && runStart >= 0) {
          parts.push(`M${runStart + margin},${r + margin}h${c - runStart}v1h-${c - runStart}z`);
          runStart = -1;
        }
      }
    }
    return `<svg class="qr-svg" viewBox="0 0 ${dim} ${dim}" width="${opts.size || 220}" height="${opts.size || 220}" role="img" aria-label="节点分享二维码" shape-rendering="crispEdges"><rect width="${dim}" height="${dim}" fill="#ffffff"/><path d="${parts.join('')}" fill="#111111"/></svg>`;
  }

  global.HSPRXQR = {
    encode: encodeQR,
    toSvg: renderQRSvg
  };
})(typeof window !== 'undefined' ? window : globalThis);
