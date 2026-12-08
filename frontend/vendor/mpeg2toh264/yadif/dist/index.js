const ae = "" + new URL("assets/worker-DQdCME2y.js", import.meta.url).href, k = `#version 300 es
void main() {
  // From the vertex index alone. There is no geometry here worth a buffer.
  vec2 corner = vec2((gl_VertexID << 1) & 2, gl_VertexID & 2);
  gl_Position = vec4(corner * 2.0 - 1.0, 0.0, 1.0);
}
`;
function S(n, e, i) {
  const t = n.createProgram(), s = H(n, n.VERTEX_SHADER, i), r = H(n, n.FRAGMENT_SHADER, e);
  if (n.attachShader(t, s), n.attachShader(t, r), n.linkProgram(t), n.deleteShader(s), n.deleteShader(r), !n.getProgramParameter(t, n.LINK_STATUS)) {
    const o = n.getProgramInfoLog(t);
    throw n.deleteProgram(t), new Error(
      `the deinterlacer failed to link: ${o ?? "no reason given"}`
    );
  }
  return t;
}
function H(n, e, i) {
  const t = n.createShader(e);
  if (!t) throw new Error("the deinterlacer could not create a shader");
  if (n.shaderSource(t, i), n.compileShader(t), !n.getShaderParameter(t, n.COMPILE_STATUS)) {
    const s = n.getShaderInfoLog(t);
    throw n.deleteShader(t), new Error(
      `the deinterlacer failed to compile: ${s ?? "no reason given"}`
    );
  }
  return t;
}
const le = `#version 300 es
precision highp float;
uniform sampler2D uTexture;
in vec2 vTextureCoord;
uniform vec3 uTextColor;
uniform vec3 uBackColor;
out vec4 fragColor;

void main() {
  float a = texture(uTexture, vTextureCoord)[3];
  fragColor = vec4(uTextColor * a + uBackColor * (1.0 - a), 1.0);
}
`, ce = `#version 300 es
precision highp float;
in vec4 aVertexPosition;
in vec2 aTextureCoord;
uniform mat4 uMatrix;
uniform mat3 uUvMatrix;
out vec2 vTextureCoord;
out vec3 vTextColor;

void main() {
  gl_Position = uMatrix * aVertexPosition;
  vTextureCoord = vec2(uUvMatrix * vec3(aTextureCoord, 1.0));
}
`;
function ue(n, e) {
  const i = S(n, le, ce), t = n.getAttribLocation(i, "aVertexPosition"), s = n.getAttribLocation(i, "aTextureCoord"), r = n.getUniformLocation(i, "uTexture"), o = n.getUniformLocation(i, "uMatrix"), h = n.getUniformLocation(i, "uUvMatrix"), A = n.getUniformLocation(i, "uTextColor"), l = n.getUniformLocation(i, "uBackColor");
  if (r == null || o == null || h == null || A == null || l == null)
    throw new Error(
      "failed to initialize DEBUG_FRAGMENT_SHADER, DEBUG_VERTEX_SHADER"
    );
  const a = n.createBuffer(), f = n.createBuffer();
  return {
    gl: n,
    ...fe(n, e),
    program: i,
    programUniforms: {
      vertex: t,
      textureCoord: s,
      texture: r,
      matrix: o,
      uvMatrix: h,
      textColor: A,
      backColor: l
    },
    positionBuffer: a,
    textureBuffer: f
  };
}
function fe(n, e) {
  const i = new OffscreenCanvas(0, 0), t = i.getContext("2d"), s = /* @__PURE__ */ new Map();
  let r = 0;
  const o = 0;
  let h = 1;
  t.font = e, t.fillStyle = "white";
  for (let l = 32; l < 128; l++) {
    const a = String.fromCharCode(l), f = t.measureText(a), d = Math.ceil(
      f.actualBoundingBoxDescent + f.actualBoundingBoxAscent + 1
    ), u = Math.ceil(
      f.actualBoundingBoxLeft + f.actualBoundingBoxRight + 1
    );
    s.set(a, {
      x: r,
      y: o,
      width: u,
      height: d,
      metrics: f
    }), h = Math.max(h, d), r += u;
  }
  i.width = r, i.height = h, t.font = e, t.fillStyle = "white";
  for (const [l, a] of s)
    t.fillText(
      l,
      Math.floor(a.x + a.metrics.actualBoundingBoxLeft + 1),
      Math.floor(a.metrics.actualBoundingBoxAscent + 1)
    );
  const A = n.createTexture();
  return n.bindTexture(n.TEXTURE_2D, A), n.texParameteri(n.TEXTURE_2D, n.TEXTURE_MIN_FILTER, n.LINEAR), n.texParameteri(n.TEXTURE_2D, n.TEXTURE_MAG_FILTER, n.LINEAR), n.texParameteri(n.TEXTURE_2D, n.TEXTURE_WRAP_S, n.CLAMP_TO_EDGE), n.texParameteri(n.TEXTURE_2D, n.TEXTURE_WRAP_T, n.CLAMP_TO_EDGE), n.texImage2D(n.TEXTURE_2D, 0, n.RGBA, n.RGBA, n.UNSIGNED_BYTE, i), { fontTexture: A, chars: s, textureSize: { width: r, height: h } };
}
function de(n) {
  const e = n.gl;
  e.deleteBuffer(n.positionBuffer), e.deleteBuffer(n.textureBuffer), e.deleteTexture(n.fontTexture), e.deleteProgram(n.program);
}
function me(n, e, i, t, s, r, o) {
  const h = [], A = [], l = i;
  for (const d of e) {
    if (d === `
`) {
      i = l, t += o;
      continue;
    }
    const u = n.chars.get(d);
    if (u == null)
      continue;
    if (u.width === 1) {
      i += u.metrics.width;
      continue;
    }
    const m = Math.floor(i - u.metrics.actualBoundingBoxLeft), p = Math.floor(t - u.metrics.actualBoundingBoxAscent), c = m + u.width, v = p + u.height;
    h.push(m, p), A.push(u.x, u.y), h.push(m, v), A.push(u.x, u.y + u.height), h.push(m + u.width, v), A.push(u.x + u.width, u.y + u.height), h.push(c, v), A.push(u.x + u.width, u.y + u.height), h.push(m, p), A.push(u.x, u.y), h.push(c, p), A.push(u.x + u.width, u.y), i += u.metrics.width;
  }
  const a = n.gl;
  a.useProgram(n.program), a.bindBuffer(a.ARRAY_BUFFER, n.positionBuffer), a.bufferData(a.ARRAY_BUFFER, new Float32Array(h), a.STATIC_DRAW), a.vertexAttribPointer(
    n.programUniforms.vertex,
    2,
    a.FLOAT,
    !1,
    0,
    0
  ), a.enableVertexAttribArray(n.programUniforms.vertex), a.bindBuffer(a.ARRAY_BUFFER, n.textureBuffer), a.bufferData(
    a.ARRAY_BUFFER,
    new Float32Array(A),
    a.STATIC_DRAW
  ), a.vertexAttribPointer(
    n.programUniforms.textureCoord,
    2,
    a.FLOAT,
    !1,
    0,
    0
  ), a.enableVertexAttribArray(n.programUniforms.textureCoord), a.activeTexture(a.TEXTURE0), a.bindTexture(a.TEXTURE_2D, n.fontTexture), a.uniform1i(n.programUniforms.texture, 0), a.uniform3fv(n.programUniforms.textColor, [1, 1, 1]), a.uniform3fv(n.programUniforms.backColor, [0, 0, 0]);
  function f(d, u, m) {
    const p = [];
    for (let c = 0; c < u; c++)
      for (let v = 0; v < d; v++)
        p.push(m[v * d + c]);
    return p;
  }
  a.uniformMatrix4fv(n.programUniforms.matrix, !1, f(4, 4, [
    1 / (s / 2),
    0,
    0,
    -1,
    0,
    -2 / r,
    0,
    1,
    0,
    0,
    1,
    0,
    0,
    0,
    0,
    1
  ])), a.uniformMatrix3fv(n.programUniforms.uvMatrix, !1, f(3, 3, [
    1 / n.textureSize.width,
    0,
    0,
    0,
    1 / n.textureSize.height,
    0,
    0,
    0,
    1
  ])), a.viewport(0, 0, s, r), a.enable(a.BLEND), a.blendFunc(a.SRC_ALPHA, a.ONE_MINUS_SRC_ALPHA), a.drawArrays(a.TRIANGLES, 0, h.length / 2), a.disable(a.BLEND);
}
const E = {
  /** This frame's first field is the previous frame's first field. */
  firstRepeatsPrevious: 0,
  /** This frame's second field is the next frame's second field. */
  secondRepeatsNext: 1,
  /** This frame's second field is the previous frame's second field. */
  secondRepeatsPrevious: 2,
  /** The previous frame's second field was the one before's. */
  previousSecondRepeated: 3,
  /** This frame's first field is the next frame's first field. */
  firstRepeatsNext: 4,
  /** The previous frame's first field was the one before's. */
  previousFirstRepeated: 5,
  phase: 6
}, g = 7, ie = 2, pe = 4e-3, X = 1, ve = 2, P = 10, Ee = {
  a: "uA",
  b: "uB",
  fieldMetrics: "uFieldMetrics",
  first: "uFirst",
  size: "uSize"
}, se = 16, re = 8, we = `#version 300 es

precision highp float;

uniform sampler2D uA;
uniform sampler2D uB;
uniform sampler2D uFieldMetrics;

/** The parity of the field captured first. */
uniform int uFirst;
uniform ivec2 uSize;

layout(location = 0) out vec4 outSecond;
layout(location = 1) out vec4 outFirst;

float luma(vec3 c)
{
  return dot(c, vec3(0.2126, 0.7152, 0.0722));
}

vec4 measure(float diff, float signedDiff, float total, float threshold)
{
  diff /= total;
  return vec4(diff, diff > threshold ? 1.0 : 0.0, diff, signedDiff / total);
}

void main()
{
  const int BLOCK_W = ${se};
  const int BLOCK_H = ${re};

  ivec2 block = ivec2(gl_FragCoord.xy);
  ivec2 base = ivec2(block.x * BLOCK_W, block.y * BLOCK_H * 2);

  // Even and odd frame lines, summed apart.
  float diffEven = 0.0;
  float diffOdd = 0.0;
  // The plain differences, signs kept: a fade moves them all one way.
  float signedEven = 0.0;
  float signedOdd = 0.0;
  int totalEven = 0;
  int totalOdd = 0;

  for (int y = 0; y < BLOCK_H; ++y) {
    for (int x = 0; x < BLOCK_W; ++x) {
      ivec2 p = base + ivec2(x, y * 2);

      if (p.x < uSize.x && p.y < uSize.y) {
        float a = luma(texelFetch(uA, p, 0).rgb);
        float b = luma(texelFetch(uB, p, 0).rgb);

        // Ignore small compression artifacts when accumulating differences at moving edges.
        diffEven += max(abs(a - b) - 8.0 / 255.0, 0.0);
        signedEven += a - b;
        totalEven += 1;
      }
      p.y += 1;
      if (p.x < uSize.x && p.y < uSize.y) {
        float a = luma(texelFetch(uA, p, 0).rgb);
        float b = luma(texelFetch(uB, p, 0).rgb);

        diffOdd += max(abs(a - b) - 8.0 / 255.0, 0.0);
        signedOdd += a - b;
        totalOdd += 1;
      }
    }
  }

  float run = texelFetch(uFieldMetrics, ivec2(${E.phase}, 0), 0)[1];
  float threshold = run == 0.0 ? 0.025 : (run <= 10.0 ? 0.11 : 0.15);

  vec4 even = measure(diffEven, signedEven, float(totalEven), threshold);
  vec4 odd = measure(diffOdd, signedOdd, float(totalOdd), threshold);
  outFirst = uFirst == 0 ? even : odd;
  outSecond = uFirst == 0 ? odd : even;
}
`, be = {
  second: "uSecond",
  first: "uFirst",
  size: "uSize"
}, B = 8, ge = `#version 300 es
precision highp float;

uniform sampler2D uSecond;
uniform sampler2D uFirst;

uniform ivec2 uSize;

layout(location = 0) out vec4 outSecond;
layout(location = 1) out vec4 outFirst;

void main()
{
  ivec2 dst = ivec2(gl_FragCoord.xy);
  ivec2 base = dst * ${B};

  vec4 second = vec4(0.0);
  vec4 first = vec4(0.0);

  for (int y = 0; y < ${B}; ++y) {
    for (int x = 0; x < ${B}; ++x) {
      ivec2 p = base + ivec2(x, y);

      if (p.x < uSize.x && p.y < uSize.y) {
        vec4 value = texelFetch(uSecond, p, 0);
        second[0] = max(second[0], value[0]);
        second.yzw += value.yzw;
        value = texelFetch(uFirst, p, 0);
        first[0] = max(first[0], value[0]);
        first.yzw += value.yzw;
      }
    }
  }

  outSecond = second;
  outFirst = first;
}
`, xe = {
  previous: "uPrevious",
  second: "uSecond",
  first: "uFirst",
  size: "uSize",
  blocks: "uBlocks"
}, Te = `#version 300 es
precision highp float;

uniform sampler2D uPrevious;
uniform sampler2D uSecond;
uniform sampler2D uFirst;

/** The size of the reduced comparisons. */
uniform ivec2 uSize;
/** The size, in blocks, of what each comparison was measured in. */
uniform ivec2 uBlocks;

out vec4 outValue;

vec4 previous(int metric) {
  return texelFetch(uPrevious, ivec2(metric, 0), 0);
}

/**
 * Fold what REDUCTION left into one texel. Two fields apart by more than
 * FIELD_SIGNED_MEAN_MAX on average count every block as differing.
 */
vec4 fold(sampler2D reduced) {
  vec4 sum = vec4(0.0);
  for (int y = 0; y < uSize.y; ++y) {
    for (int x = 0; x < uSize.x; ++x) {
      vec4 value = texelFetch(reduced, ivec2(x, y), 0);
      sum[0] = max(sum[0], value[0]);
      sum.yzw += value.yzw;
    }
  }
  float blocks = max(float(uBlocks.x * uBlocks.y), 1.0);
  float signedMean = sum[3] / blocks;
  float differing = abs(signedMean) > ${pe} ? blocks : sum[1];
  return vec4(sum[0], differing, sum[2] / blocks, signedMean);
}

bool same(float differing) {
  return differing <= ${ie}.0;
}

// A repeated field changes less than the opposite field.
// Distinguish motion shared by both fields from a still image with small absolute differences.
bool repeats(vec4 field, vec4 other) {
  return same(field[1]) &&
    (max(field[0], other[0]) < 0.025 || field[2] < other[2] * 0.75);
}

/** The phase texel, (phase, run), from the six comparisons' differing counts. */
vec4 decide(vec4 last, vec4 dFirstRepeatsPrevious, vec4 dSecondRepeatsNext,
            vec4 dSecondRepeatsPrevious, vec4 dPreviousSecondRepeated,
            vec4 dFirstRepeatsNext, vec4 dPreviousFirstRepeated)
{
  bool firstRepeatsPrevious = repeats(dFirstRepeatsPrevious, dSecondRepeatsPrevious);
  bool secondRepeatsNext = repeats(dSecondRepeatsNext, dFirstRepeatsNext);
  bool secondRepeatsPrevious = repeats(dSecondRepeatsPrevious, dFirstRepeatsPrevious);
  bool previousSecondRepeated = repeats(dPreviousSecondRepeated, dPreviousFirstRepeated);
  bool firstRepeatsNext = repeats(dFirstRepeatsNext, dSecondRepeatsNext);
  bool previousFirstRepeated = repeats(dPreviousFirstRepeated, dPreviousSecondRepeated);
  bool still = (firstRepeatsPrevious && secondRepeatsPrevious) || (secondRepeatsNext && firstRepeatsNext);

  int previous = int(last[0]);
  float run = last[1];
  // What each phase looks like: one field repeats, the other plainly does not.
  bool looks1 = firstRepeatsPrevious && !secondRepeatsPrevious;
  bool looks2 = secondRepeatsNext && !firstRepeatsNext;
  bool looks3 = secondRepeatsPrevious && !firstRepeatsPrevious;
  bool looks4 = previousSecondRepeated && !previousFirstRepeated;
  bool looks5 = firstRepeatsNext && !secondRepeatsNext;

  int expected = previous == 0 ? 0 : (previous == 5 ? 1 : previous + 1);
  bool expectedRepeat =
    expected == 1 ? firstRepeatsPrevious :
    expected == 2 ? secondRepeatsNext :
    expected == 3 ? secondRepeatsPrevious :
    expected == 4 ? previousSecondRepeated :
    expected == 5 ? firstRepeatsNext : false;
  bool expectedLooks =
    expected == 1 ? looks1 :
    expected == 2 ? looks2 :
    expected == 3 ? looks3 :
    expected == 4 ? looks4 :
    expected == 5 ? looks5 : false;
  bool believed = run >= ${P}.0;
  bool carried = believed ? expectedRepeat : expectedLooks;

  int phase = 0;
  if (expected != 0 && carried) {
    phase = expected;
    run += 1.0;
  } else if (expected != 0 && (still || expectedRepeat)) {
    // Uninformative: keeps the cycle's place, counts only once believed.
    phase = expected;
    if (believed) run += 1.0;
  } else if (looks1) {
    phase = 1;
  } else if (looks2) {
    phase = 2;
  } else if (looks3) {
    phase = 3;
  } else if (looks4) {
    phase = 4;
  } else if (looks5) {
    phase = 5;
  }
  if (phase != expected) run = phase != 0 ? 1.0 : 0.0;
  return vec4(float(phase), run, 0.0, 0.0);
}

void main()
{
  int metric = int(gl_FragCoord.x);
  // The comparisons against the next frame become, a frame later, the ones
  // against the previous frame, and those the ones before.
  if (metric == ${E.firstRepeatsPrevious}) {
    outValue = previous(${E.firstRepeatsNext});
  } else if (metric == ${E.secondRepeatsNext}) {
    outValue = fold(uSecond);
  } else if (metric == ${E.secondRepeatsPrevious}) {
    outValue = previous(${E.secondRepeatsNext});
  } else if (metric == ${E.previousSecondRepeated}) {
    outValue = previous(${E.secondRepeatsPrevious});
  } else if (metric == ${E.firstRepeatsNext}) {
    outValue = fold(uFirst);
  } else if (metric == ${E.previousFirstRepeated}) {
    outValue = previous(${E.firstRepeatsPrevious});
  } else {
    outValue = decide(
      previous(${E.phase}),
      previous(${E.firstRepeatsNext}),
      fold(uSecond),
      previous(${E.secondRepeatsNext}),
      previous(${E.secondRepeatsPrevious}),
      fold(uFirst),
      previous(${E.firstRepeatsPrevious})
    );
  }
}
`, R = 16, ye = 8, Fe = {
  prev: "uPrev",
  cur: "uCur",
  first: "uFirst",
  size: "uSize"
}, Re = `#version 300 es
precision highp float;
precision highp int;

uniform sampler2D uPrev;
uniform sampler2D uCur;
/** The parity of the lines of the field captured first. */
uniform int uFirst;
uniform ivec2 uSize;

out vec4 outValue;

const float COMB = 8.0 / 255.0;

float luma(sampler2D image, int x, int y) {
  int line = y < 0 ? -y : (y >= uSize.y ? 2 * (uSize.y - 1) - y : y);
  vec3 c = texelFetch(image, ivec2(x, clamp(line, 0, uSize.y - 1)), 0).rgb;
  return dot(c, vec3(0.2126, 0.7152, 0.0722));
}

bool combed(float above2, float above, float pixel, float below, float below2) {
  float d1 = pixel - above;
  float d2 = pixel - below;
  return ((d1 > COMB && d2 > COMB) || (d1 < -COMB && d2 < -COMB)) &&
    abs(above2 + 4.0 * pixel + below2 - 3.0 * (above + below)) > 6.0 * COMB;
}

void main() {
  // Block rows count from the top of the frame, as the filter reads them.
  ivec2 block = ivec2(gl_FragCoord.xy);
  ivec2 base = block * ${R};
  float standing = 0.0;
  float woven = 0.0;
  for (int dy = 0; dy < ${R}; ++dy) {
    int y = base.y + dy;
    if (y >= uSize.y || (y & 1) == uFirst) continue;
    for (int dx = 0; dx < ${R}; ++dx) {
      int x = base.x + dx;
      if (x >= uSize.x) break;
      float current = luma(uCur, x, y);
      float previous = luma(uPrev, x, y);
      if (abs(current - previous) <= COMB) continue;
      // The first field's lines either side are the same whichever second
      // field is woven between them.
      float above = luma(uCur, x, y - 1);
      float below = luma(uCur, x, y + 1);
      if (combed(luma(uCur, x, y - 2), above, current, below, luma(uCur, x, y + 2)))
        standing += 1.0;
      if (combed(luma(uPrev, x, y - 2), above, previous, below, luma(uPrev, x, y + 2)))
        woven += 1.0;
    }
  }
  outValue = vec4(standing, woven, 0.0, 0.0);
}
`, De = {
  prev: "uPrev",
  cur: "uCur",
  next: "uNext",
  size: "uSize",
  parity: "uParity",
  tff: "uTff",
  spatialCheck: "uSpatialCheck",
  debug: "uDebug",
  film: "uFilm",
  second: "uSecond",
  phase: "uPhase",
  fieldMetrics: "uFieldMetrics",
  comb: "uComb"
}, Me = `#version 300 es
precision highp float;
precision highp int;

uniform sampler2D uPrev;
uniform sampler2D uCur;
uniform sampler2D uNext;
uniform sampler2D uFieldMetrics;
uniform sampler2D uComb;
/** The size of a frame in texels. */
uniform ivec2 uSize;
/** The parity of the lines that are kept; the others are interpolated. */
uniform int uParity;
/** Whether the first field of a frame is its top field. */
uniform int uTff;
/** Whether the temporal bound is widened by the local vertical range. */
uniform bool uSpatialCheck;
uniform bool uDebug;
uniform bool uFilm;
uniform bool uSecond;
uniform int uPhase;

out vec4 fragColor;

/**
 * A texel, with the edges of the frame mirrored.
 *
 * The reference reflects its line offsets on the first and last line rather
 * than reading outside the frame, and this is the same thing said once.
 */
vec3 fetch(sampler2D image, int x, int y) {
  int line = y < 0 ? -y : (y >= uSize.y ? 2 * (uSize.y - 1) - y : y);
  return texelFetch(image, ivec2(clamp(x, 0, uSize.x - 1), clamp(line, 0, uSize.y - 1)), 0).rgb;
}

/**
 * Interpolate the missing line along whichever direction the picture runs in.
 *
 * a..g are the seven texels of the line above and h..n those of the line
 * below, both centred on the pixel being built. The straight vertical average
 * is the starting point, and each candidate direction is taken only if the
 * three differences across it are smaller than the best so far; the steeper
 * pair of directions is only considered when the shallower one was an
 * improvement, which is what keeps a busy picture from finding an edge that is
 * not there.
 */
vec3 spatialPredictor(vec3 a, vec3 b, vec3 c, vec3 d, vec3 e, vec3 f, vec3 g,
                      vec3 h, vec3 i, vec3 j, vec3 k, vec3 l, vec3 m, vec3 n) {
  vec3 pred = (d + k) * 0.5;
  vec3 best = abs(c - j) + abs(d - k) + abs(e - l);

  vec3 score = abs(b - k) + abs(c - l) + abs(d - m);
  vec3 taken = vec3(lessThan(score, best));
  pred = mix(pred, (c + l) * 0.5, taken);
  best = mix(best, score, taken);

  score = abs(a - l) + abs(b - m) + abs(c - n);
  taken *= vec3(lessThan(score, best));
  pred = mix(pred, (b + m) * 0.5, taken);
  best = mix(best, score, taken);

  score = abs(d - i) + abs(e - j) + abs(f - k);
  taken = vec3(lessThan(score, best));
  pred = mix(pred, (e + j) * 0.5, taken);
  best = mix(best, score, taken);

  score = abs(e - h) + abs(f - i) + abs(g - j);
  taken *= vec3(lessThan(score, best));
  pred = mix(pred, (f + i) * 0.5, taken);

  return pred;
}

/**
 * Hold the spatial guess to what the moving picture allows.
 *
 * p2 is where the line would be if nothing moved -- the average of the same
 * line in the two frames that bracket this moment -- and the three temporal
 * differences say how much did move. The spatial guess is then clamped to that
 * distance from p2: still picture, and the answer is the line that is really
 * there; motion, and the interpolation is free to take over.
 */
vec3 temporalPredictor(vec3 A, vec3 B, vec3 C, vec3 D, vec3 E, vec3 F,
                       vec3 G, vec3 H, vec3 I, vec3 J, vec3 K, vec3 L,
                       vec3 spatialPred, bool skipCheck) {
  vec3 p0 = (C + H) * 0.5;
  vec3 p1 = F;
  vec3 p2 = (D + I) * 0.5;
  vec3 p3 = G;
  vec3 p4 = (E + J) * 0.5;

  vec3 tdiff0 = abs(D - I) * 0.5;
  vec3 tdiff1 = (abs(A - F) + abs(B - G)) * 0.5;
  vec3 tdiff2 = (abs(K - F) + abs(G - L)) * 0.5;

  vec3 diff = max(tdiff0, max(tdiff1, tdiff2));

  if (!skipCheck) {
    vec3 hi = max(p2 - p3, max(p2 - p1, min(p0 - p1, p4 - p3)));
    vec3 lo = min(p2 - p3, min(p2 - p1, max(p0 - p1, p4 - p3)));
    diff = max(diff, max(lo, -hi));
  }

  return clamp(spatialPred, p2 - diff, p2 + diff);
}

/**
 * Build one interpolated pixel.
 *
 * prev2 and next2 are the frames the missing line is bracketed by, which is
 * not the same pair as prev and next: the field being rebuilt is half a frame
 * from one of its neighbours and one and a half from the other, and it is the
 * near pair that says what the picture looked like around this moment. prev
 * and next themselves are still read, for the two motion measurements.
 */
vec3 filterPixel(sampler2D prev2, sampler2D next2, int x, int y) {
  vec3 a = fetch(uCur, x - 3, y - 1);
  vec3 b = fetch(uCur, x - 2, y - 1);
  vec3 c = fetch(uCur, x - 1, y - 1);
  vec3 d = fetch(uCur, x, y - 1);
  vec3 e = fetch(uCur, x + 1, y - 1);
  vec3 f = fetch(uCur, x + 2, y - 1);
  vec3 g = fetch(uCur, x + 3, y - 1);

  vec3 h = fetch(uCur, x - 3, y + 1);
  vec3 i = fetch(uCur, x - 2, y + 1);
  vec3 j = fetch(uCur, x - 1, y + 1);
  vec3 k = fetch(uCur, x, y + 1);
  vec3 l = fetch(uCur, x + 1, y + 1);
  vec3 m = fetch(uCur, x + 2, y + 1);
  vec3 n = fetch(uCur, x + 3, y + 1);

  // Within three texels of either side there is no room to look along an edge,
  // so the reference takes the vertical average there and so does this.
  bool interior = x >= 3 && x + 3 < uSize.x;
  vec3 spatialPred = interior ? spatialPredictor(a, b, c, d, e, f, g, h, i, j, k, l, m, n)
                              : (d + k) * 0.5;

  vec3 A = fetch(uPrev, x, y - 1);
  vec3 B = fetch(uPrev, x, y + 1);
  vec3 C = fetch(prev2, x, y - 2);
  vec3 D = fetch(prev2, x, y);
  vec3 E = fetch(prev2, x, y + 2);
  vec3 F = d;
  vec3 G = k;
  vec3 H = fetch(next2, x, y - 2);
  vec3 I = fetch(next2, x, y);
  vec3 J = fetch(next2, x, y + 2);
  vec3 K = fetch(uNext, x, y - 1);
  vec3 L = fetch(uNext, x, y + 1);

  // The first and last line the filter builds have only one line of picture
  // outside them, so the range the spatial check would be measured over is not
  // there. The reference drops the check on those two lines.
  bool skipCheck = !uSpatialCheck || y < 2 || y + 2 >= uSize.y;
  return temporalPredictor(A, B, C, D, E, F, G, H, I, J, K, L, spatialPred, skipCheck);
}

int firstParity() {
  return uTff != 0 ? 0 : 1;
}

bool same(int metric) {
  return texelFetch(uFieldMetrics, ivec2(metric, 0), 0)[1] <= ${ie}.0;
}

/** The pulldown phase the detection gave this frame, or 0. See film-shader.ts. */
int detectedPhase() {
  vec4 phase = texelFetch(uFieldMetrics, ivec2(${E.phase}, 0), 0);
  // Deinterlace each field normally until the cadence is confirmed.
  return phase[1] >= ${P}.0 ? int(phase[0]) : 0;
}

bool isMixedPhase(int phase) {
  return phase == ${X} || phase == ${ve};
}

/** Detect new combing in phase 4, whose cadence is inferred from previous repeats. */
bool movingComb(vec3 pixel, int x, int y) {
  vec3 above = fetch(uCur, x, y - 1);
  vec3 below = fetch(uCur, x, y + 1);
  vec3 comb = max(min(above, below) - pixel, pixel - max(above, below));
  // Phase 3 is a complete film frame, so use its vertical detail as the reference.
  // Preserve existing horizontal lines and interpolate only pixels with new combing.
  vec3 previous = fetch(uPrev, x, y);
  vec3 previousAbove = fetch(uPrev, x, y - 1);
  vec3 previousBelow = fetch(uPrev, x, y + 1);
  vec3 previousComb = max(min(previousAbove, previousBelow) - previous,
                          previous - max(previousAbove, previousBelow));
  return any(greaterThan(comb, max(previousComb, vec3(0.0)) + vec3(8.0 / 255.0)));
}

const int DEBUG_BAR_CELL = 32;
const int DEBUG_BAR_WIDTH = DEBUG_BAR_CELL * 7;
const int DEBUG_BAR_HEIGHT = 16;

vec3 debugBar(int x) {
  int cell = x / DEBUG_BAR_CELL;
  bool lit = x % DEBUG_BAR_CELL >= DEBUG_BAR_CELL - 4;
  if (cell == 6) return lit || uSecond ? vec3(1.0, 0.0, 0.0) : vec3(0.0);
  return lit || same(cell) ? vec3(1.0) : vec3(0.0);
}

const int DIGIT_WIDTH = 24;
const int DIGIT_HEIGHT = 60;

bool digitLit(int digit, int x, int y) {
  bool a = y < 20;
  bool b = x >= 20 && y < 40;
  bool c = x >= 20 && y >= 40;
  bool d = y >= 56;
  bool e = x < 4 && y >= 40;
  bool f = x < 4 && y < 40;
  bool g = y >= 36 && y < 40;
  switch (digit) {
    case 1: return b || c;
    case 2: return a || b || d || e || g;
    case 3: return a || b || c || d || g;
    case 4: return b || c || f || g;
    case 5: return a || c || d || f || g;
    default: return false;
  }
}

void main() {
  ivec2 at = ivec2(gl_FragCoord.xy);
  int x = at.x;
  // The framebuffer counts its rows from the bottom and a frame from the top.
  int y = uSize.y - 1 - at.y;

  vec3 rgb;
  if (uFilm && uDebug && y < DEBUG_BAR_HEIGHT && x < DEBUG_BAR_WIDTH) {
    rgb = debugBar(x);
  } else if (uFilm && uDebug && x < DIGIT_WIDTH && y < DIGIT_HEIGHT && uPhase > 0) {
    rgb = digitLit(uPhase, x, y) ? vec3(1.0, 0.0, 0.0) : vec3(0.0);
  } else if (uFilm && !uSecond && detectedPhase() != 0) {
    bool mixed = isMixedPhase(detectedPhase());
    rgb = mixed && (y & 1) != firstParity()
      ? texelFetch(uPrev, ivec2(x, y), 0).rgb
      : texelFetch(uCur, ivec2(x, y), 0).rgb;
    // A block the weave would leave combed -- a cut, a fade or a telop that
    // does not follow the cadence -- is filtered like video instead.
    vec4 comb = texelFetch(uComb, ivec2(x / ${R}, y / ${R}), 0);
    bool combedBlock = (mixed ? comb[1] : comb[0]) > ${ye}.0;
    if ((y & 1) != uParity &&
        (combedBlock || (detectedPhase() == 4 && movingComb(rgb, x, y))))
      rgb = filterPixel(uPrev, uCur, x, y);
  } else if ((y & 1) == uParity) {
    rgb = texelFetch(uCur, ivec2(x, y), 0).rgb;
  } else if ((uParity ^ uTff) != 0) {
    // The first field of the frame: the moment it holds sits between the
    // previous frame and the second field of this one.
    rgb = filterPixel(uPrev, uCur, x, y);
  } else {
    rgb = filterPixel(uCur, uNext, x, y);
  }
  fragColor = vec4(rgb, 1.0);
}
`, T = { phase: 0, run: 0 };
function L(n, e, i) {
  return Object.fromEntries(
    Object.entries(i).map(([t, s]) => [
      t,
      n.getUniformLocation(e, s)
    ])
  );
}
class V {
  #i;
  #n;
  #e;
  #o;
  #t;
  #r;
  #d;
  #u;
  #b;
  /** The block comparisons of both fields, and the same folded most of the way. */
  #E = null;
  #w = null;
  /** Combed pixels per block of the frame being filtered, both ways of weaving it. */
  #A = null;
  /** The field metrics (see FIELD_METRICS) of this frame and the one before. */
  #h = null;
  /** Which of the two holds the newest metrics. */
  #c = 0;
  /** The metrics being read back asynchronously. */
  #a = null;
  #s = null;
  #l = 0;
  #I = 0;
  /** The last metrics read back, laid out as FIELD_METRICS says. */
  metrics = new Float32Array(g * 4);
  #f = 0;
  #p = 0;
  constructor(e) {
    this.#i = e, this.#n = S(
      e,
      we,
      k
    ), this.#e = L(
      e,
      this.#n,
      Ee
    ), this.#o = S(
      e,
      ge,
      k
    ), this.#t = L(
      e,
      this.#o,
      be
    ), this.#r = S(
      e,
      Te,
      k
    ), this.#d = L(e, this.#r, xe), this.#u = S(e, Re, k), this.#b = L(e, this.#u, Fe);
  }
  /** The newest measurements, or null before any frame has been measured. */
  get texture() {
    return this.#h?.[this.#c]?.textures[0] ?? null;
  }
  /**
   * Combed pixels per block of the frame last measured by `measureComb`, or
   * null before one has been. See COMB_FRAGMENT_SHADER.
   */
  get combTexture() {
    return this.#A?.textures[0] ?? null;
  }
  /** The size of the frames to be measured, which sizes the block grid. */
  resize(e, i) {
    e === this.#f && i === this.#p || (this.#f = e, this.#p = i, this.#M());
  }
  /** Forget every measurement: the next frame starts a cycle from nothing. */
  reset() {
    const e = this.#i;
    e.deleteSync(this.#s), this.#s = null, this.#l = 0;
    const i = this.#h?.[this.#c];
    if (!i) return;
    const t = new Float32Array(g * 4);
    for (let s = 0; s < E.phase; s++)
      t[s * 4 + 1] = 1;
    e.bindTexture(e.TEXTURE_2D, i.textures[0] ?? null), e.texSubImage2D(
      e.TEXTURE_2D,
      0,
      0,
      0,
      g,
      1,
      e.RGBA,
      e.FLOAT,
      t
    );
  }
  /**
   * Detect the pulldown phase of `cur`, the frame being filtered, against
   * `next`, and start reading it back. Only the two comparisons against the
   * next frame are measured; the rest are earlier ones moved along a frame.
   * `first` is the parity of the field that was captured first.
   */
  detect(e, i, t) {
    const s = this.#i;
    if (this.#f === 0 || this.#p === 0) return;
    this.#_();
    const r = this.#E, o = this.#w, h = this.#h;
    if (r === null || o === null || h === null) return;
    const A = h[this.#c], l = h[1 - this.#c];
    if (s.bindFramebuffer(s.FRAMEBUFFER, r.framebuffer), s.useProgram(this.#n), this.#R(0, e, this.#e.a), this.#R(1, i, this.#e.b), this.#R(2, A.textures[0], this.#e.fieldMetrics), s.uniform1i(this.#e.first, t), s.uniform2i(this.#e.size, this.#f, this.#p), s.viewport(0, 0, r.width, r.height), s.drawArrays(s.TRIANGLES, 0, 3), s.bindFramebuffer(s.FRAMEBUFFER, o.framebuffer), s.useProgram(this.#o), this.#R(0, r.textures[0], this.#t.second), this.#R(1, r.textures[1], this.#t.first), s.uniform2i(this.#t.size, r.width, r.height), s.viewport(0, 0, o.width, o.height), s.drawArrays(s.TRIANGLES, 0, 3), s.bindFramebuffer(s.FRAMEBUFFER, l.framebuffer), s.useProgram(this.#r), this.#R(0, A.textures[0], this.#d.previous), this.#R(1, o.textures[0], this.#d.second), this.#R(2, o.textures[1], this.#d.first), s.uniform2i(this.#d.size, o.width, o.height), s.uniform2i(this.#d.blocks, r.width, r.height), s.viewport(0, 0, g, 1), s.drawArrays(s.TRIANGLES, 0, 3), this.#c = 1 - this.#c, this.#l++, this.#s !== null) {
      s.bindFramebuffer(s.FRAMEBUFFER, null);
      return;
    }
    this.#I = this.#l, s.bindBuffer(s.PIXEL_PACK_BUFFER, this.#a), s.readPixels(0, 0, g, 1, s.RGBA, s.FLOAT, 0), s.bindBuffer(s.PIXEL_PACK_BUFFER, null), s.bindFramebuffer(s.FRAMEBUFFER, null), this.#s = s.fenceSync(s.SYNC_GPU_COMMANDS_COMPLETE, 0), s.flush();
  }
  /**
   * Overwrite the phase of the newest frame, for one whose comparisons cannot
   * be trusted but whose place in the cycle is known some other way. The
   * readback is taken again so that it says the same, in place of any still
   * on its way.
   */
  seed(e, i) {
    const t = this.#i, s = this.#h?.[this.#c];
    s && (t.bindTexture(t.TEXTURE_2D, s.textures[0] ?? null), t.texSubImage2D(
      t.TEXTURE_2D,
      0,
      E.phase,
      0,
      1,
      1,
      t.RGBA,
      t.FLOAT,
      new Float32Array([e, i, 0, 0])
    ), t.deleteSync(this.#s), this.#I = this.#l, t.bindFramebuffer(t.FRAMEBUFFER, s.framebuffer), t.bindBuffer(t.PIXEL_PACK_BUFFER, this.#a), t.readPixels(0, 0, g, 1, t.RGBA, t.FLOAT, 0), t.bindBuffer(t.PIXEL_PACK_BUFFER, null), t.bindFramebuffer(t.FRAMEBUFFER, null), this.#s = t.fenceSync(t.SYNC_GPU_COMMANDS_COMPLETE, 0), t.flush());
  }
  /**
   * Count the combing each way of weaving `cur`, the frame being filtered,
   * would leave: as it stands, and with `prev`'s second field. `first` is the
   * parity of the field that was captured first.
   */
  measureComb(e, i, t) {
    const s = this.#i;
    if (this.#f === 0 || this.#p === 0) return;
    this.#_();
    const r = this.#A;
    r !== null && (s.bindFramebuffer(s.FRAMEBUFFER, r.framebuffer), s.useProgram(this.#u), this.#R(0, e, this.#b.prev), this.#R(1, i, this.#b.cur), s.uniform1i(this.#b.first, t), s.uniform2i(this.#b.size, this.#f, this.#p), s.viewport(0, 0, r.width, r.height), s.drawArrays(s.TRIANGLES, 0, 3), s.bindFramebuffer(s.FRAMEBUFFER, null));
  }
  /**
   * The phase of the last frame measured, once the GPU has handed it back,
   * and null while it is still on its way. It is handed back once.
   */
  poll() {
    const e = this.#i, i = this.#s;
    if (i === null || this.#a === null) return null;
    switch (e.clientWaitSync(i, 0, 0)) {
      case e.ALREADY_SIGNALED:
      case e.CONDITION_SATISFIED:
        return e.bindBuffer(e.PIXEL_PACK_BUFFER, this.#a), e.getBufferSubData(e.PIXEL_PACK_BUFFER, 0, this.metrics), e.bindBuffer(e.PIXEL_PACK_BUFFER, null), e.deleteSync(i), this.#s = null, {
          phase: this.metrics[E.phase * 4] ?? 0,
          run: this.metrics[E.phase * 4 + 1] ?? 0,
          age: this.#l - this.#I
        };
      default:
        return null;
    }
  }
  destroy() {
    const e = this.#i;
    if (this.#M(), this.#h !== null) {
      for (const i of this.#h) C(e, i);
      this.#h = null;
    }
    e.deleteSync(this.#s), this.#s = null, e.deleteBuffer(this.#a), this.#a = null, e.deleteProgram(this.#n), e.deleteProgram(this.#o), e.deleteProgram(this.#r), e.deleteProgram(this.#u);
  }
  #R(e, i, t) {
    const s = this.#i;
    s.activeTexture(s.TEXTURE0 + e), s.bindTexture(s.TEXTURE_2D, i ?? null), s.uniform1i(t, e);
  }
  #M() {
    const e = this.#i;
    this.#E !== null && C(e, this.#E), this.#w !== null && C(e, this.#w), this.#A !== null && C(e, this.#A), this.#E = null, this.#w = null, this.#A = null;
  }
  /** Everything detect needs that is not there yet. */
  #_() {
    const e = this.#i;
    if (this.#E === null || this.#w === null || this.#A === null) {
      this.#M();
      const i = Math.ceil(this.#f / se), t = Math.ceil(this.#p / (re * 2));
      this.#E = M(e, i, t, 2), this.#w = M(
        e,
        Math.ceil(i / B),
        Math.ceil(t / B),
        2
      ), this.#A = M(
        e,
        Math.ceil(this.#f / R),
        Math.ceil(this.#p / R),
        1
      );
    }
    this.#h === null && (this.#h = [
      M(e, g, 1, 1),
      M(e, g, 1, 1)
    ], this.#c = 0, this.reset()), this.#a === null && (this.#a = e.createBuffer(), e.bindBuffer(e.PIXEL_PACK_BUFFER, this.#a), e.bufferData(
      e.PIXEL_PACK_BUFFER,
      this.metrics.byteLength,
      e.STREAM_COPY
    ), e.bindBuffer(e.PIXEL_PACK_BUFFER, null));
  }
}
function M(n, e, i, t) {
  const s = n.createFramebuffer();
  n.bindFramebuffer(n.FRAMEBUFFER, s);
  const r = [];
  for (let A = 0; A < t; A++) {
    const l = n.createTexture();
    n.bindTexture(n.TEXTURE_2D, l), n.texParameteri(n.TEXTURE_2D, n.TEXTURE_MIN_FILTER, n.NEAREST), n.texParameteri(n.TEXTURE_2D, n.TEXTURE_MAG_FILTER, n.NEAREST), n.texImage2D(
      n.TEXTURE_2D,
      0,
      n.RGBA32F,
      e,
      i,
      0,
      n.RGBA,
      n.FLOAT,
      null
    ), n.framebufferTexture2D(
      n.FRAMEBUFFER,
      n.COLOR_ATTACHMENT0 + A,
      n.TEXTURE_2D,
      l,
      0
    ), r.push(l);
  }
  n.drawBuffers(r.map((A, l) => n.COLOR_ATTACHMENT0 + l));
  const o = n.checkFramebufferStatus(n.FRAMEBUFFER) === n.FRAMEBUFFER_COMPLETE;
  n.bindFramebuffer(n.FRAMEBUFFER, null);
  const h = { framebuffer: s, textures: r, width: e, height: i };
  if (!o)
    throw C(n, h), new Error("failed to allocate framebuffer");
  return h;
}
function C(n, { framebuffer: e, textures: i }) {
  n.deleteFramebuffer(e);
  for (const t of i) n.deleteTexture(t);
}
function F(n, e = 0, i = n.length) {
  const t = new DataView(n.buffer, n.byteOffset, n.byteLength), s = [];
  for (let r = e; r < i; ) {
    if (r + 8 > i) throw new Error("Incomplete MP4 box");
    const o = t.getUint32(r);
    if (o < 8 || r + o > i) throw new Error("Invalid MP4 box size");
    s.push({
      type: String.fromCharCode(...n.subarray(r + 4, r + 8)),
      start: r,
      body: r + 8,
      end: r + o
    }), r += o;
  }
  return s;
}
function _e(n, e) {
  for (const i of F(n, e.body, e.end).filter(
    (t) => t.type === "trak"
  )) {
    let t = i;
    for (const s of ["mdia", "minf", "stbl", "stsd"]) {
      const r = F(n, t.body, t.end).find(
        (o) => o.type === s
      );
      if (!r) break;
      t = r;
    }
    if (t.type === "stsd")
      for (const s of F(n, t.body + 8, t.end)) {
        if (s.type !== "avc1") continue;
        const r = F(n, s.body + 78, s.end).find(
          (A) => A.type === "avcC"
        );
        if (!r) throw new Error("AVC sample entry has no avcC");
        const o = n.slice(r.body, r.end);
        return { codec: "avc1." + Array.from(o.subarray(1, 4)).map((A) => A.toString(16).padStart(2, "0")).join(""), description: o };
      }
  }
  return null;
}
class Se {
  #i;
  #n = null;
  #e = null;
  /** Compressed frames within the MSE buffer, retained at normal speed for seeks and later accelerated playback. */
  #o = [];
  #t = 0;
  #r = null;
  #d = [];
  /** Timestamps of one-tick duplicate pictures needed only as open-GOP decoding references. */
  #u = /* @__PURE__ */ new Set();
  #b = !1;
  #E = !1;
  #w = !1;
  #A = !1;
  #h = !1;
  #c = /* @__PURE__ */ new WeakMap();
  constructor(e) {
    this.#i = e, e.addEventListener("seeking", this.#s), e.addEventListener("ratechange", this.#s);
  }
  get active() {
    return this.#A;
  }
  /** Receive input in MSE append order; the caller retains ownership of the original ArrayBuffer. */
  append(e) {
    if (this.#w) return;
    const i = new Uint8Array(e), t = new DataView(e);
    try {
      for (const r of F(i)) {
        if (r.type === "moov") {
          this.#n = _e(i, r);
          const o = this.#n;
          o && VideoDecoder.isConfigSupported(o).then((h) => {
            this.#c.set(o, h.supported === !0);
          }).catch((h) => this.#l(h));
        }
        if (!(r.type !== "moof" || this.#n === null))
          for (const o of F(i, r.body, r.end).filter(
            (h) => h.type === "traf"
          )) {
            const h = F(i, o.body, o.end), A = h.find((m) => m.type === "tfhd");
            if (!A || t.getUint32(A.body + 4) !== 1) continue;
            const l = h.find((m) => m.type === "tfdt"), a = h.find((m) => m.type === "trun");
            if (!l || !a || t.getUint32(l.body) !== 16777216 || t.getUint32(a.body) !== 16781057)
              throw new Error("Unexpected mpeg2toh264 video fragment layout");
            let f = Number(t.getBigUint64(l.body + 4)), d = r.start + t.getInt32(a.body + 8);
            const u = t.getUint32(a.body + 4);
            if (a.body + 12 + u * 16 > a.end)
              throw new Error("Incomplete video samples");
            for (let m = 0; m < u; m++) {
              const p = a.body + 12 + m * 16, c = t.getUint32(p), v = t.getUint32(p + 4), w = t.getUint32(p + 8), x = t.getInt32(p + 12);
              if (d < 0 || d + v > i.length)
                throw new Error("Video sample outside fragment");
              this.#o.push({
                config: this.#n,
                decodeTime: f / 9e4,
                timestamp: Math.round((f + x) * 1e6 / 9e4),
                duration: Math.round(c * 1e6 / 9e4),
                type: w & 65536 ? "delta" : "key",
                data: i.subarray(d, d + v)
              }), f += c, d += v;
            }
          }
      }
      const s = this.#i.buffered;
      if (s.length > 0) {
        let r = 0;
        for (let o = 0; o < (this.#A ? this.#t : this.#o.length); o++) {
          const h = this.#o[o];
          h.type === "key" && h.timestamp / 1e6 <= s.start(0) && (r = o);
        }
        r > 0 && (this.#o.splice(0, r), this.#t = Math.max(0, this.#t - r));
      }
    } catch (s) {
      this.#l(s);
    }
  }
  /** Return undefined to use the video element, or null to wait for the next decoded frame. */
  take() {
    if (this.#w || this.#i.playbackRate <= 1.25 || this.#n === null || this.#c.get(this.#n) !== !0) {
      this.#A && this.#s();
      return;
    }
    this.#A || (this.#s(), this.#A = !0);
    const e = this.#i.currentTime;
    try {
      for (; this.#t < this.#o.length && (this.#r?.decodeQueueSize ?? 0) < 6 && this.#d.length < 12; ) {
        const t = this.#o[this.#t];
        if (t.decodeTime > e + 0.25) break;
        if (this.#e !== t.config) {
          if (this.#r) {
            if (!this.#E) {
              this.#E = !0;
              const r = this.#r;
              r.flush().then(() => {
                this.#r === r && (r.close(), this.#r = null, this.#e = null, this.#E = !1);
              }).catch((o) => {
                this.#r === r && this.#l(o);
              });
            }
            break;
          }
          const s = new VideoDecoder({
            output: (r) => {
              this.#r !== s ? r.close() : this.#a(r);
            },
            error: (r) => {
              this.#r === s && this.#l(r);
            }
          });
          this.#r = s, this.#r.configure(t.config), this.#e = t.config;
        }
        (t.duration ?? 0) < 1e3 && this.#u.add(t.timestamp), this.#r.decode(new EncodedVideoChunk(t)), this.#t++;
      }
      if (this.#b && this.#t === this.#o.length && this.#r && !this.#E) {
        this.#E = !0;
        const t = this.#r;
        t.flush().catch((s) => {
          this.#r === t && this.#l(s);
        });
      }
    } catch (t) {
      this.#l(t);
      return;
    }
    const i = this.#d[0];
    return !i || i.timestamp / 1e6 > e + 3e-3 * this.#i.playbackRate ? this.#h ? null : void 0 : (this.#h = !0, this.#d.shift());
  }
  #a = (e) => {
    this.#u.delete(e.timestamp) || e.timestamp / 1e6 < this.#i.currentTime - (this.#h ? 0.1 : 0.04) ? e.close() : this.#d.push(e);
  };
  #s = () => {
    this.#r && this.#r.state !== "closed" && this.#r.close(), this.#r = null, this.#e = null;
    for (const e of this.#d) e.close();
    this.#d = [], this.#u.clear(), this.#E = !1, this.#A = !1, this.#h = !1, this.#t = 0;
    for (let e = 0; e < this.#o.length; e++) {
      const i = this.#o[e];
      i.type === "key" && i.timestamp / 1e6 <= this.#i.currentTime && (this.#t = e);
    }
  };
  finish() {
    this.#b = !0;
  }
  /** Release the decoder and undisplayed frames while the filter is stopped. */
  suspend() {
    this.#s();
  }
  reset() {
    this.#s(), this.#o = [], this.#t = 0, this.#n = null, this.#b = !1, this.#w = !1;
  }
  destroy() {
    this.reset(), this.#i.removeEventListener("seeking", this.#s), this.#i.removeEventListener("ratechange", this.#s);
  }
  #l(e) {
    this.#s(), this.#w = !0, console.warn("mpeg2toh264: decoded video input unavailable", e);
  }
}
const ne = [
  "mozParsedFrames",
  "mozDecodedFrames",
  "mozPresentedFrames",
  "mozPaintedFrames"
];
function he(n) {
  return ne.every((e) => e in n);
}
function Ce(n) {
  return n.ownerDocument?.defaultView?.performance.timeOrigin ?? performance.timeOrigin;
}
function Pe() {
  return typeof HTMLVideoElement < "u" && (he(HTMLVideoElement.prototype) || typeof HTMLVideoElement.prototype.requestVideoFrameCallback == "function");
}
const Be = 250, ke = 500;
class Le {
  #i;
  #n;
  #e;
  #o = null;
  #t = null;
  #r = null;
  #d = null;
  #u = !0;
  #b = null;
  #E = null;
  #w = 0;
  #A;
  #h;
  #c = null;
  #a = null;
  #s = null;
  #l = null;
  #I = 0;
  #f = [];
  #p = [];
  constructor(e, i) {
    if (this.#i = e, this.#n = i, this.#e = he(e) ? e : null, this.#A = this.#e === null && typeof VideoFrame < "u", this.#h = this.#A && e.playbackRate > 1, this.#e) {
      for (const t of ["emptied", "seeking", "seeked"])
        e.addEventListener(t, this.#N);
      for (const t of ["pause", "playing", "waiting", "ratechange"])
        e.addEventListener(t, this.#H);
    }
    if (this.#A)
      for (const t of [
        "loadeddata",
        "playing",
        "pause",
        "ended",
        "seeking",
        "seeked",
        "emptied",
        "ratechange"
      ])
        e.addEventListener(t, this.#M);
  }
  /** Whether acquisition uses the captured pictures' own timestamps. */
  get captureDriven() {
    return this.#h;
  }
  request(e) {
    if (this.#t === null) {
      if (this.#t = e, this.#h) {
        this.#_();
        return;
      }
      this.#o = this.#e ? requestAnimationFrame(this.#Y) : this.#i.requestVideoFrameCallback(this.#O);
    }
  }
  cancel() {
    this.#o !== null && (this.#e ? cancelAnimationFrame(this.#o) : this.#i.cancelVideoFrameCallback(this.#o)), this.#o = null, this.#t = null, this.#c?.(), this.#c = null, this.#s !== null && this.#i.cancelVideoFrameCallback(this.#s), this.#s = null, this.#R(), this.#l = null, this.#f = [], this.#h = this.#A && this.#i.playbackRate > 1, this.#N();
  }
  destroy() {
    this.cancel();
    for (const e of ["emptied", "seeking", "seeked"])
      this.#i.removeEventListener(e, this.#N);
    for (const e of ["pause", "playing", "waiting", "ratechange"])
      this.#i.removeEventListener(e, this.#H);
    for (const e of [
      "loadeddata",
      "playing",
      "pause",
      "ended",
      "seeking",
      "seeked",
      "emptied",
      "ratechange"
    ])
      this.#i.removeEventListener(e, this.#M);
  }
  /** Deliver pending input on the rendering window's refresh, before drawing. */
  flush(e) {
    if (this.#h)
      for (this.#i.ownerDocument !== this.#a && (this.#c?.(), this.#c = null, this.#_()); this.#p.length > 0 && this.#t !== null; ) {
        const i = this.#p.shift(), t = i.frame;
        try {
          this.#oe(e, {
            width: t.visibleRect?.width ?? t.codedWidth,
            height: t.visibleRect?.height ?? t.codedHeight,
            mediaTime: t.timestamp / 1e6,
            presentedFrames: i.count,
            // A picture held until this refresh is scheduled no earlier than now.
            expectedDisplayTime: Math.max(i.at, e),
            timeOrigin: performance.timeOrigin,
            frame: t
          });
        } finally {
          t.close();
        }
      }
  }
  #R() {
    for (const e of this.#p) e.frame.close();
    this.#p = [];
  }
  #M = (e) => {
    const i = this.#A && this.#i.playbackRate > 1;
    if (i !== this.#h) {
      const t = this.#t;
      this.cancel(), this.#h = i, t !== null && this.request(t);
      return;
    }
    ["seeking", "seeked", "emptied", "ratechange"].includes(e.type) && (this.#l = null, this.#f = []), this.#h && ((e.type === "pause" || e.type === "ended") && this.flush(performance.now()), this.#R(), this.#c?.(), this.#c = null, this.#t !== null && this.#_());
  };
  #_() {
    if (!this.#h || this.#c !== null || this.#t === null || (this.#i.paused || this.#i.ended) && this.#l !== null)
      return;
    this.#s === null && typeof this.#i.requestVideoFrameCallback == "function" && (this.#s = this.#i.requestVideoFrameCallback(
      this.#Ve
    ));
    const e = Math.max(4, 8 / Math.max(1, this.#i.playbackRate)), i = this.#i.ownerDocument?.defaultView;
    if (this.#a = this.#i.ownerDocument, i) {
      const t = i.setTimeout(this.#he, e);
      this.#c = () => i.clearTimeout(t);
    } else {
      const t = setTimeout(this.#he, e);
      this.#c = () => clearTimeout(t);
    }
  }
  #Ve = () => {
    this.#s = null, this.#c?.(), this.#c = null, this.#he();
  };
  #he = () => {
    this.#c = null;
    const e = this.#i;
    if (this.#t === null) return;
    if (e.readyState < 2 || e.seeking) {
      this.#_();
      return;
    }
    let i, t = !1;
    try {
      const s = this.#n?.();
      if (s === null) {
        this.#_();
        return;
      }
      t = s !== void 0, i = s ?? new VideoFrame(e);
    } catch (s) {
      if (!(s instanceof DOMException) || s.name !== "InvalidStateError")
        throw s;
      this.#_();
      return;
    }
    if (i.timestamp === this.#l)
      i.close();
    else {
      let s = 1;
      if (this.#l !== null) {
        const o = i.timestamp - this.#l;
        if (o > 1e3 && o < 25e4 && (this.#f.push(o), this.#f.length > 7 && this.#f.shift()), o > 0 && this.#f.length > 0) {
          const h = [...this.#f].sort((l, a) => l - a), A = h[Math.floor(h.length / 2)];
          s = Math.max(1, Math.round(o / A));
        }
      }
      this.#l = i.timestamp, this.#I += s;
      const r = performance.now() + (t ? (i.timestamp / 1e6 - e.currentTime) * 1e3 / e.playbackRate : 0);
      for (this.#p.push({ frame: i, at: r, count: this.#I }); this.#p.length > 4; ) this.#p.shift().frame.close();
    }
    this.#_();
  };
  #H = () => {
    this.#b = null, this.#E = null, this.#w = 0;
  };
  #N = () => {
    this.#r = null, this.#d = null, this.#u = !0, this.#H();
  };
  /** Native acquisition: pass the report on, with the clock it was made on. */
  #O = (e, i) => {
    this.#oe(e, {
      width: i.width,
      height: i.height,
      mediaTime: i.mediaTime,
      presentedFrames: i.presentedFrames,
      expectedDisplayTime: i.expectedDisplayTime,
      timeOrigin: Ce(this.#i)
    });
  };
  #oe = (e, i) => {
    const t = this.#t;
    this.#o = null, this.#t = null, t?.(e, i);
  };
  #Y = (e) => {
    const i = this.#e, t = ne.map((h) => i[h]);
    this.#r?.some((h, A) => t[A] < h) && this.#N(), this.#r = t;
    const s = i.mozPaintedFrames, r = !i.seeking && i.readyState >= 2 && i.videoWidth > 0 && i.videoHeight > 0, o = this.#d === null && (s > 0 || i.paused && (i.mozPresentedFrames > 0 || i.mozDecodedFrames > 0));
    if (r && (o || this.#d !== null && s !== this.#d)) {
      if (this.#b !== null && e - this.#b > ke && (this.#H(), this.#u = !0), !i.paused && !i.ended) {
        const A = this.#E;
        if (A && e - A.at >= Be) {
          const l = s - A.frames;
          if (l > 0) {
            const a = (e - A.at) / l;
            a >= 4 && a <= 200 && (this.#w = this.#w ? this.#w + (a - this.#w) * 0.25 : a);
          }
          this.#E = null;
        }
        this.#E ??= { at: e, frames: s };
      }
      this.#b = e, this.#d = s;
      const h = this.#u;
      this.#u = !1, this.#oe(e, {
        width: i.videoWidth,
        height: i.videoHeight,
        // Used only to select source scan/size metadata on the media timeline.
        // It is deliberately NOT used as the frame identity or field clock.
        mediaTime: i.currentTime,
        presentedFrames: s,
        // The counters report no display time. The poll that found the frame
        // is the best stand-in, and it was taken on this module's clock --
        // not the video node's window, which may be a different one.
        expectedDisplayTime: e,
        timeOrigin: performance.timeOrigin,
        mozTiming: { periodMs: this.#w, discontinuity: h }
      });
    } else
      this.#o = requestAnimationFrame(this.#Y);
  };
}
let oe = null;
function Ue(n) {
  oe = n;
}
const Ie = 0.5, b = 4, z = 5, y = z + 1, $ = 1e3, Q = 4, U = 200, Ne = 0.25, Oe = 1e3 / 60, Ge = `#version 300 es
void main() {
  // One triangle over the whole viewport, from the vertex index alone. There
  // is no geometry here worth a buffer: every pixel is the fragment shader's.
  vec2 corner = vec2((gl_VertexID << 1) & 2, gl_VertexID & 2);
  gl_Position = vec4(corner * 2.0 - 1.0, 0.0, 1.0);
}
`, Xe = 0.75, ze = 0.1, Z = 1, We = 0.02, He = 0.1, Y = 1, Ve = 4, I = 5, $e = 4, j = 1001 / 3e4, _ = 3, Qe = 60, Ze = 3, Ye = {
  2: 0,
  3: 0.25,
  4: 0.5,
  5: 0.75
}, je = `#version 300 es
precision highp float;
uniform sampler2D uField;
uniform bool uFlip;
out vec4 fragColor;
void main() {
  ivec2 position = ivec2(gl_FragCoord.xy);
  if (uFlip) position.y = textureSize(uField, 0).y - 1 - position.y;
  fragColor = texelFetch(uField, position, 0);
}
`;
function ht() {
  return Pe() && typeof WebGL2RenderingContext < "u";
}
const qe = {
  requestAnimationFrame: (n) => requestAnimationFrame(n),
  cancelAnimationFrame: (n) => cancelAnimationFrame(n)
};
class ot extends EventTarget {
  /** Receive fMP4 from the player and decode supplemental input only above 1.25x playback speed. */
  encodedVideo;
  #i;
  #n;
  #e;
  #o;
  #t;
  /** The pulldown detection, built only while the `film` option needs it. */
  #r = null;
  #d;
  #u;
  /** The program that copies a filtered picture onto the canvas. */
  #b;
  #E;
  #w;
  #A = [];
  /** Somewhere to filter a field into, and to read it back out of. */
  #h = [];
  /** Which output slot was written last; the next one follows round the ring. */
  #c = y - 1;
  /** The draw path currently shown on the canvas, retained for snapshots. */
  #a = null;
  /** Filtered fields waiting for their moment, oldest first. */
  #s = [];
  /** The requestAnimationFrame() loop that puts them up, which is all that draws on the canvas. */
  #l = null;
  #I = 0;
  /** Deliver captured pictures on the page's refresh during faster playback. */
  #f = null;
  /** The document the owner-change listener is on, if any. */
  #p = null;
  #R;
  /** The gap between animation frames: as near as the page gets to the screen. */
  #M = Oe;
  /** Where the refresh grid fitted to the animation frames stands. (otya) */
  #_ = 0;
  /** How far ahead of its animation frame the last picture shown stood. (otya) */
  #Ve = 0;
  #he = 0;
  #H = 0;
  /** The last picture chained onto the schedule; a break restarts it. (otya) */
  #N = null;
  /** What makes the pictures between pictures, and the last picture put up. */
  #O = null;
  #oe = null;
  /** The pair the interpolator was last handed. */
  #Y = null;
  /** What puts the pictures up at a size of its own, and the size it chose. */
  #j = null;
  #Pe = null;
  /** The size the canvas is shown at, in device pixels. */
  #fe = null;
  /** A picture-sized texture to filter or interpolate into for the scaler. */
  #q = null;
  /**
   * Drop the presentation queue and restart the schedule from the clock.
   * Every schedule restart goes through here (otya nulls #lastScheduled at
   * each queue clear): the old chain's clock no longer applies, so keeping
   * it would either count a phantom resync or pop freshly queued pictures
   * as late. Restart accounting for cadence changes lives in #schedule.
   */
  #P() {
    this.#s.length = 0, this.#N = null, this.#oe = null, this.#H = 0;
  }
  /** The `<div>` this put around the element, so it can be taken away again. */
  #de = null;
  #lt;
  #$e;
  #K;
  #me;
  #Ae = 0;
  /** otya GPU pulldown path: enabled by the `film` option (see below). */
  #V;
  #k;
  /** How long a frame lasts in wall time, from what the frames themselves say. */
  #y = 0;
  /** The size of a frame as it is coded, which is what a texture holds. */
  #D = 0;
  #C = 0;
  /** Where the newest frame is. The two before it follow round the ring. */
  #L = b - 1;
  /** How many of the held frames are consecutive, up to HISTORY. */
  #g = 0;
  #J = 0;
  /** presentedFrames at the last ingested frame; pairs with #lastMediaTime. */
  #Qe = 0;
  /** A destination frame that arrived before the browser finished seeking. */
  #Be = !1;
  #x = !1;
  /** Cancels work suspended inside a synchronous owner callback. */
  #ae = 0;
  #Ze = !1;
  #G = !1;
  #T = null;
  #pe = [];
  #U = !1;
  #ct;
  #ut;
  #F;
  #ve;
  #ee;
  #ft;
  #m = null;
  #v;
  #ke = !1;
  #dt = 0;
  #mt = !1;
  #ui = 0;
  #Le = !1;
  #Ye = !1;
  #Ee = null;
  #fi = 0;
  #Ue = /* @__PURE__ */ new Map();
  /** Everything the next report is counted from. See DeinterlaceStats. */
  #B = {
    filtered: 0,
    missed: 0,
    degraded: 0,
    discontinuities: 0,
    resynced: 0,
    late: 0,
    queueResetted: 0
  };
  /** `presentedFrames` of the last frame the callback saw; 0 before any. */
  #Ie = 0;
  /** When the last frame the filter took arrived, to see the gaps between. */
  #je = 0;
  #qe = 0;
  #te = 0;
  #we = 0;
  #le = 0;
  #be = 0;
  #ge = 0;
  #xe;
  #Ke = [];
  #Te = [];
  #Ne = 0;
  #ye = 0;
  #Oe = 0;
  #Fe = 0;
  /** The last phase read back from the GPU, and how many frames ago it was for. */
  #Re = T;
  #ce = 0;
  /** The phase of the frame being filtered: #known advanced by #knownAge. */
  #S = T;
  #$ = !1;
  /**
   * Where the cycle was when a frame was last seen locked to it. A broadcast
   * can cut between soft pulldown, which is progressive pictures with repeat
   * flags, and the same film laid down as interlaced frames, every few seconds
   * and without losing its place in the cycle, so this outlives those cuts.
   */
  #X = null;
  /** How many of the coming frames take their phase from `#cadence`. */
  #z = 0;
  /**
   * Whether the frames being seeded follow a missed frame rather than
   * progressive pictures, so that the first of them is not one of those.
   */
  #De = !1;
  #Me = null;
  #Ut = "";
  /** Debug only: frames given each phase (0 for none), and repeats dropped. */
  #Je = [0, 0, 0, 0, 0, 0];
  #pt = 0;
  /**
   * Why requested film reconstruction is currently degraded, or null while
   * healthy. The `film` option stays as the caller set it;
   * only the engine stands down, so this is never a silent option change.
   */
  #ue = null;
  /** Last worker-reported filmError, to derive the page-side failure event. */
  #vt = null;
  #Et = 0;
  constructor(e, i = {}, t = null) {
    super(), this.#e = e, this.#K = i.doubleRate ?? !1, this.#me = i.spatialCheck ?? !0, this.#V = i.debug ?? !1, this.#k = i.film ?? !1, this.#O = i.interpolator ?? null, this.#j = i.scaler ?? null, this.#ct = i.onStats, this.#ut = i.onFailure, this.#F = t, this.#ee = t ? "main" : i.rendering ?? "main", this.#ft = i.workerUrl ?? oe, this.#v = this.#ee === "main" ? "main" : "idle", this.#n = t ? t.canvas : document.createElement("canvas"), this.#i = t?.canvas ?? (this.#ee === "main" ? this.#n : document.createElement("canvas")), this.#ve = e, t || (this.#n.style.cssText = "position:absolute;pointer-events:none;visibility:hidden");
    const s = this.#i.getContext("webgl2", {
      // Keep the underlying video in Chromium's compositor to receive frame notifications at the source rate.
      alpha: !0,
      antialias: !1,
      depth: !1,
      stencil: !1,
      preserveDrawingBuffer: !1,
      powerPreference: "high-performance"
    });
    if (!(s instanceof WebGL2RenderingContext))
      throw new Error("this browser has no WebGL2");
    this.#t = s, this.#k && (this.#Ot(), this.#r = new V(s)), this.#d = q(s, Me);
    const r = this.#d;
    this.#u = Object.fromEntries(
      Object.entries(De).map(([o, h]) => [
        o,
        s.getUniformLocation(r, h)
      ])
    ), this.#b = q(s, je), this.#E = s.getUniformLocation(this.#b, "uField"), this.#w = s.getUniformLocation(this.#b, "uFlip"), this.#xe = s.getExtension(
      "EXT_disjoint_timer_query_webgl2"
    ), this.#i.addEventListener(
      "webglcontextlost",
      this.#ci
    ), this.#lt = t ? null : new ResizeObserver(() => this.#We()), this.#$e = t ? null : new ResizeObserver(([o]) => {
      if (!o) return;
      const h = this.#n.ownerDocument?.defaultView?.devicePixelRatio || 1, A = {
        width: Math.round(o.contentRect.width * h),
        height: Math.round(o.contentRect.height * h)
      }, l = o.devicePixelContentBoxSize?.[0];
      this.#fe = l && Math.abs(l.inlineSize - A.width) <= 1 && Math.abs(l.blockSize - A.height) <= 1 ? { width: l.inlineSize, height: l.blockSize } : A, this.#kt();
    }), this.#R = t ? null : new MutationObserver(() => {
      this.#n.ownerDocument !== this.#p && this.#We();
    }), this.encodedVideo = !t && typeof VideoDecoder < "u" ? new Se(e) : null, this.#o = new Le(e, () => this.encodedVideo?.take()), e.addEventListener("emptied", this.#Ai), e.addEventListener("resize", this.#ni), e.addEventListener("pause", this.#ne), e.addEventListener("ended", this.#ne), e.addEventListener("seeking", this.#li), e.addEventListener("seeked", this.#ne), e.addEventListener("ratechange", this.#ne);
  }
  get running() {
    return this.#x && (this.#T?.interlaced ?? !0);
  }
  /** The HTML canvas currently placed over the media element. */
  get canvas() {
    return this.#n;
  }
  /** Field order for the current scan state, defaulting to top-field-first. */
  get #It() {
    return this.#T?.topFieldFirst !== !1;
  }
  /** The same public filter options for either rendering target. */
  #Nt() {
    return {
      doubleRate: this.#K,
      spatialCheck: this.#me,
      film: this.#k,
      debug: this.#V
    };
  }
  /** Whether the caller wants filtering, independently of the current source. */
  get enabled() {
    return this.#Ze;
  }
  set enabled(e) {
    this.#Ze = e, this.#gt(), this.#m?.postMessage({
      type: "enabled",
      enabled: e
    });
  }
  /** Update whether the source needs filtering and which field comes first. */
  set scan(e) {
    const i = this.#T?.interlaced !== e?.interlaced, t = i || this.#T?.topFieldFirst !== e?.topFieldFirst;
    this.#T = e, !(t && (!this.#Se() || this.#T !== e)) && (this.#m?.postMessage({ type: "scan", scan: e }), t && (this.#g = 0, this.#P(), this.#Q(), this.#W(), i && (this.#y = 0), this.#a = null, this.#Z(!1)), this.#gt(), t && ((e?.interlaced ?? !0) && (this.#F || this.#v === "main") ? this.#ze() : this.#Dt()));
  }
  get scan() {
    return this.#T;
  }
  set videoTimeline(e) {
    this.#pe = e, this.#m?.postMessage({
      type: "timeline",
      videoTimeline: e
    }), e.length === 0 && (this.#T = null), this.#gt();
  }
  get videoTimeline() {
    return this.#pe;
  }
  /**
   * What to put on the screen for fullscreen: the `<div>` holding both the
   * element and the canvas once there is one, and the element itself before
   * that. Fullscreening the element alone would leave the canvas behind in
   * the page, and with it the only deinterlaced picture there is.
   */
  get container() {
    return this.#de ?? this.#e;
  }
  /** Whether a picture goes up for every field rather than every frame. */
  get doubleRate() {
    return this.#K;
  }
  set doubleRate(e) {
    e !== this.#K && (this.#K = e, this.#_e(), this.#P(), this.#bt());
  }
  get spatialCheck() {
    return this.#me;
  }
  set spatialCheck(e) {
    e !== this.#me && (this.#me = e, this.#_e());
  }
  get film() {
    return this.#k;
  }
  set film(e) {
    const i = this.#m ? this.#vt : this.#ue;
    if (!(e === this.#k && (e === !1 || i === null))) {
      if (this.#m) {
        this.#k = e, this.#_e(e ? "film" : void 0);
        return;
      }
      if (e) {
        if (!this.#Se()) return;
        try {
          this.#Gt();
        } catch (t) {
          this.#k = !0, this.#_e(), this.#et(
            `film detector unavailable: ${t instanceof Error ? t.message : String(t)}`
          );
          return;
        }
      }
      if (this.#k = e, this.#_e(), !e) {
        if (!this.#Se()) return;
        this.#$ = !1, this.#S = T, this.#Q(), this.#W(), this.#r?.destroy(), this.#r = null;
      }
      this.#bt();
    }
  }
  get debug() {
    return this.#V;
  }
  set debug(e) {
    e !== this.#V && (this.#V = e, this.#_e());
  }
  get interpolator() {
    return this.#O;
  }
  set interpolator(e) {
    e !== this.#O && (this.#O = e, this.#Y = null, this.#P(), this.#bt());
  }
  get scaler() {
    return this.#j;
  }
  /**
   * Setting the same scaler again asks it for the size afresh, for a page
   * that changed something the size depends on that this cannot see.
   */
  set scaler(e) {
    this.#j = e, this.#kt();
  }
  /** Whether pictures are queued for presentation by the frame loop. */
  get #wt() {
    return this.#K || this.#k || (this.#O?.wants("frame") ?? !1);
  }
  #bt() {
    this.#G || (this.#wt ? (this.#D > 0 && this.#ri(), (this.#T?.interlaced ?? !0) && (this.#F || this.#v === "main") && this.#ze()) : (this.#a = null, this.#Z(!1), this.#He()));
  }
  /** Apply mutable filter settings to the existing Worker and canvas. */
  #_e(e) {
    this.#m?.postMessage({
      type: "settings",
      options: this.#Nt(),
      retryFilm: e
    });
  }
  #Ot() {
    if (this.#t.getExtension("EXT_color_buffer_float") === null)
      throw new Error("film needs EXT_color_buffer_float");
  }
  /** Build the GPU pulldown detector the `film` option needs, or throw. */
  #Gt() {
    this.#Ot(), this.#r ??= new V(this.#t), this.#D > 0 && this.#r.resize(this.#D, this.#C);
  }
  #gt() {
    this.#Ze && (this.#pe.length > 0 || (this.#T?.interlaced ?? !0)) ? this.start() : this.stop();
  }
  /** Start the bundled Worker when the required transfer APIs are available. */
  #di() {
    return this.#F || this.#ee === "main" ? !1 : this.#v === "starting" || this.#v === "active" ? !0 : typeof Worker < "u" && typeof VideoFrame < "u" && typeof OffscreenCanvas < "u" && this.#ft !== null && "transferControlToOffscreen" in HTMLCanvasElement.prototype ? (this.#Xt(), !0) : this.#ee === "auto" ? (this.#tt(), !1) : (this.#v = "failed", this.#x = !1, !0);
  }
  /** Transfer the display canvas to a new Worker, replacing it if already transferred. */
  #Xt() {
    this.#ie(), this.#m?.terminate(), this.#m = null, this.#Le = !1, this.#Ye = !1, this.#vt = null, this.#Et = 0;
    let e = this.#n;
    if (this.#mt) {
      e = document.createElement("canvas"), e.className = this.#n.className;
      const r = this.#n.getAttribute("style");
      r === null ? e.removeAttribute("style") : e.setAttribute("style", r), e.style.visibility = "hidden", this.#n.parentElement && this.#n.replaceWith(e), this.#n = e;
    }
    const i = ++this.#dt;
    this.#v = "starting";
    let t, s;
    try {
      s = e.transferControlToOffscreen(), this.#mt = !0, t = new Worker(this.#ft, { type: "module" });
    } catch (r) {
      this.#Ge(
        r instanceof Error ? r.message : String(r)
      );
      return;
    }
    this.#m = t, t.onmessage = (r) => {
      i === this.#dt && this.#mi(r.data);
    }, t.onerror = (r) => {
      i === this.#dt && (r.preventDefault(), this.#Ge(r.message || "the deinterlacer worker failed"));
    }, t.postMessage(
      {
        type: "initialize",
        canvas: s,
        options: this.#Nt(),
        scan: this.#T,
        videoTimeline: this.#pe,
        enabled: this.#x,
        video: this.#Tt()
      },
      [s]
    );
  }
  /** Apply Worker notifications and release the wait for the next input frame. */
  #mi(e) {
    switch (e.type) {
      case "ready":
        this.#v = "active", this.#x && (this.#Xe(), this.#ot());
        break;
      case "failed":
        this.#Ge(e.message);
        break;
      case "consumed": {
        this.#Le = !1, this.#Ye = !0;
        const i = this.#Ee;
        this.#Ee = null, i && this.#Wt(i);
        break;
      }
      case "visibility":
        this.#n.style.visibility = e.visible ? "visible" : "hidden";
        break;
      case "stats": {
        const i = {
          ...e.stats,
          dropped: this.#e.getVideoPlaybackQuality?.().droppedVideoFrames ?? 0
        }, t = i.filmError ?? null, s = this.#Et;
        if (this.#vt = t, this.#Et = e.filmFailure, t !== null && e.filmFailure !== s) {
          this.dispatchEvent(
            new CustomEvent("failure", { detail: t })
          );
          try {
            this.#ut?.(t);
          } catch {
          }
        }
        this.dispatchEvent(new CustomEvent("stats", { detail: i })), this.#ct?.(i);
        break;
      }
      case "capture": {
        const i = this.#Ue.get(e.id);
        if (this.#Ue.delete(e.id), !i) {
          e.image?.close();
          break;
        }
        e.image ? i.resolve(e.image) : createImageBitmap(this.#e).then(
          i.resolve,
          i.reject
        );
        break;
      }
    }
  }
  /**
   * Tell the owner that a rendering resource failed after construction.
   * In the worker domain the boundary counts episodes: the reason travels in
   * `stats.filmError` and the page derives the event from the episode count,
   * so a film degradation is never mistaken for worker death.
   */
  #xt(e) {
    if (this.dispatchEvent(new CustomEvent("failure", { detail: e })), !this.#F)
      try {
        this.#ut?.(e);
      } catch {
      }
  }
  /**
   * Stand down film reconstruction without touching the caller's options.
   * Pictures keep flowing through plain YADIF; the reason is reported once
   * per episode through the failure event/option and `stats.filmError`.
   * Silently turning the `film` option off is not a fallback -- it would
   * rewrite the caller's 24fps intent -- so the option stays on and only
   * the engine stands down.
   */
  #et(e) {
    this.#ue !== e && (this.#ue = e, this.#$ = !1, this.#S = T, this.#Q(), this.#W(), this.#r?.destroy(), this.#r = null, this.#xt(e));
  }
  /**
   * Re-arm film reconstruction at a resource-reallocation point (start, scan
   * change, resize, or re-setting the option). The next frame retries; a
   * repeated failure degrades again and notifies as a new episode.
   */
  #Se() {
    return this.#G ? !1 : (this.#m || (this.#ue = null), !0);
  }
  /** Retry a transient Worker failure once, then show the media element if it fails again. */
  #Ge(e) {
    if (this.#v === "starting" && this.#ee === "auto" && !this.#ke) {
      this.#tt();
      return;
    }
    if (this.#zt(e), !this.#ke) {
      this.#ke = !0, this.#Xt();
      return;
    }
    console.error(`Deinterlacer Worker stopped: ${e}`), this.#v = "failed", this.#m?.terminate(), this.#m = null, this.#ie(), this.#xt(`deinterlacer worker stopped: ${e}`), this.stop();
  }
  /** Restore the main-thread canvas when automatic Worker selection fails. */
  #tt() {
    const e = this.#i;
    e.className = this.#n.className;
    const i = this.#n.getAttribute("style");
    i === null ? e.removeAttribute("style") : e.setAttribute("style", i), e.style.visibility = "hidden", this.#n.parentElement && this.#n.replaceWith(e), this.#n = e, this.#mt = !1, this.#m?.terminate(), this.#m = null, this.#v = "main", this.#ie(), this.#x && (this.#Xe(), this.#ot(), (this.#T?.interlaced ?? !0) && this.#ze());
  }
  /** Close the queued frame still owned by the page when switching renderers. */
  #ie() {
    this.#Ee?.frame.close(), this.#Ee = null;
  }
  /** Reject captures whose replies would be lost when the Worker is rebuilt. */
  #zt(e) {
    for (const i of this.#Ue.values())
      i.reject(new Error(e));
    this.#Ue.clear();
  }
  start() {
    if (!(this.#x || this.#G || this.#U) && (this.#ae++, this.#x = !0, this.#ai(), !!this.#Se())) {
      if (this.#Ci(), this.#ot(), this.#di()) {
        this.#m?.postMessage({
          type: "enabled",
          enabled: !0
        }), this.#v === "active" && this.#Xe();
        return;
      }
      this.#Xe(), (this.#T?.interlaced ?? !0) && this.#ze();
    }
  }
  /** Take the deinterlaced picture away, leaving the element's own showing. */
  stop() {
    this.#ae++, this.#x && (this.#x = !1, this.#o.cancel(), this.encodedVideo?.suspend(), this.#jt(), this.#Dt(), this.#g = 0, this.#a = null, this.#Z(!1), this.#ie(), this.#m?.postMessage({
      type: "enabled",
      enabled: !1
    }));
  }
  destroy() {
    if (!this.#G) {
      this.#G = !0, this.#Ze = !1, this.stop(), this.#m?.postMessage({ type: "destroy" }), this.#m?.terminate(), this.#m = null, this.#ie(), this.#zt("the deinterlacer was destroyed"), this.#p?.removeEventListener(
        "visibilitychange",
        this.#St
      ), this.#p = null, this.#R?.disconnect(), this.#i.removeEventListener(
        "webglcontextlost",
        this.#ci
      ), this.#o.destroy(), this.encodedVideo?.destroy(), this.#e.removeEventListener("emptied", this.#Ai), this.#e.removeEventListener("resize", this.#ni), this.#e.removeEventListener("pause", this.#ne), this.#e.removeEventListener("ended", this.#ne), this.#e.removeEventListener("seeking", this.#li), this.#e.removeEventListener("seeked", this.#ne), this.#e.removeEventListener("ratechange", this.#ne), this.#Pi();
      for (const e of this.#A) this.#t.deleteTexture(e);
      this.#A = [], this.#He(), this.#at();
      for (const e of [
        ...this.#Ke,
        ...this.#Te.map(({ q: i }) => i)
      ])
        this.#t.deleteQuery(e);
      this.#Ke.length = 0, this.#Te.length = 0, this.#r?.destroy(), this.#r = null, this.#Me !== null && (de(this.#Me), this.#Me = null), this.#t.deleteProgram(this.#d), this.#t.deleteProgram(this.#b), this.#t.getExtension("WEBGL_lose_context")?.loseContext();
    }
  }
  /**
   * Copy the picture currently represented by the deinterlacer.
   *
   * The WebGL drawing buffer is deliberately not preserved between browser
   * composites. Repeating the exact draw path of the presented picture before
   * `createImageBitmap` makes a snapshot reliable without imposing the
   * permanent cost of `preserveDrawingBuffer` on ordinary playback.
   */
  capture() {
    if (this.#v === "active" && this.#n.style.visibility === "visible" && this.#m) {
      const s = ++this.#fi, r = new Promise((o, h) => {
        this.#Ue.set(s, { resolve: o, reject: h });
      });
      return this.#m.postMessage({
        type: "capture",
        id: s,
        width: this.#e.videoWidth,
        height: this.#e.videoHeight
      }), r;
    }
    if (this.#v === "starting" || this.#v === "failed")
      return createImageBitmap(this.#e);
    const e = this.#a;
    if (this.#F && (!this.#x || this.#U || !e))
      return Promise.reject(new Error("no rendered picture is available"));
    if (!this.#x || this.#U || !e)
      return createImageBitmap(this.#e);
    e.kind === "texture" ? this.#At(e.texture, e.flip, !1) : this.#re(e.flush, e.second, null, !1);
    const i = this.#e.videoWidth, t = this.#e.videoHeight;
    return i > 0 && t > 0 && (i !== this.#i.width || t !== this.#i.height) ? createImageBitmap(this.#i, {
      resizeWidth: i,
      resizeHeight: t,
      resizeQuality: "high"
    }) : createImageBitmap(this.#i);
  }
  addEventListener(e, i, t) {
    super.addEventListener(e, i, t);
  }
  removeEventListener(e, i, t) {
    super.removeEventListener(e, i, t);
  }
  #Xe() {
    this.#F || !this.#x || this.#o.request(this.#xi);
  }
  /** Copy the element's playback state for seek and presentation timing decisions. */
  #Tt() {
    const e = [];
    for (let i = 0; i < this.#e.buffered.length; i++)
      e.push({
        start: this.#e.buffered.start(i),
        end: this.#e.buffered.end(i)
      });
    return {
      currentTime: this.#e.currentTime,
      playbackRate: this.#e.playbackRate,
      seeking: this.#e.seeking,
      paused: this.#e.paused,
      ended: this.#e.ended,
      readyState: this.#e.readyState,
      videoWidth: this.#e.videoWidth,
      videoHeight: this.#e.videoHeight,
      buffered: e
    };
  }
  /** Keep one frame in flight and the newest one waiting, staying close to the audio clock. */
  #pi(e, i, t) {
    let s;
    try {
      s = t?.clone() ?? new VideoFrame(this.#e, {
        timestamp: Math.max(0, Math.round(i.mediaTime * 1e6))
      });
    } catch (o) {
      const h = o instanceof Error ? o.message : String(o);
      this.#ee === "auto" && !this.#Ye && !this.#ke ? (this.#tt(), this.#st(e, i)) : this.#Ge(h);
      return;
    }
    const r = {
      id: ++this.#ui,
      frame: s,
      now: e,
      metadata: i,
      video: this.#Tt()
    };
    if (this.#Le) {
      this.#Ee?.frame.close(), this.#Ee = r;
      return;
    }
    this.#Wt(r);
  }
  /** Transfer the selected frame once the Worker has released the previous input. */
  #Wt(e) {
    const i = this.#m;
    if (!i || this.#v !== "active") {
      e.frame.close();
      return;
    }
    this.#Le = !0;
    const t = {
      type: "frame",
      id: e.id,
      frame: e.frame,
      metadata: e.metadata,
      video: e.video
    };
    try {
      i.postMessage(t, [e.frame]);
    } catch (s) {
      this.#Le = !1, e.frame.close();
      const r = s instanceof Error ? s.message : String(s);
      this.#ee === "auto" && !this.#Ye && !this.#ke ? (this.#tt(), this.#st(e.now, e.metadata)) : this.#Ge(r);
    }
  }
  #vi(e, i, t) {
    this.#Me == null && (this.#Me = ue(this.#t, "20px monospace")), me(this.#Me, e, i, t, this.#D, this.#C, 20);
  }
  #Ht(e) {
    if (this.#xe == null || this.#Te.length > 30)
      return;
    const i = this.#Ke.pop() ?? this.#t.createQuery();
    return this.#t.beginQuery(this.#xe.TIME_ELAPSED_EXT, i), this.#Te.push({ q: i, isField: e }), i;
  }
  #it(e) {
    this.#xe != null && (e != null && this.#t.endQuery(this.#xe.TIME_ELAPSED_EXT), this.#Te = this.#Te.filter(
      ({ q: i, isField: t }) => {
        if (this.#t.getQueryParameter(i, this.#t.QUERY_RESULT_AVAILABLE)) {
          const s = this.#t.getQueryParameter(i, this.#t.QUERY_RESULT);
          return t ? (this.#Oe += s, this.#Fe++) : (this.#Ne += s, this.#ye++), this.#Ke.push(i), !1;
        }
        return !0;
      }
    ));
  }
  #Q() {
    this.#X = null, this.#z = 0, this.#De = !1;
  }
  /**
   * Give the frame being filtered its phase from the cycle seen before the
   * progressive pictures or the missed frame, if it is one of those that
   * needs it.
   */
  #Vt(e) {
    if (this.#z === 0 || this.#X === null) return;
    const i = e - this.#X.mediaTime;
    if (i < 0 || i > Qe) {
      this.#Q();
      return;
    }
    const t = this.#z === _ && !this.#De ? Ze : (this.#X.phase - 1 + Math.round(i / j)) % I + 1;
    this.#Re = this.#S = { phase: t, run: P }, this.#ce = 0, this.#r?.seed(t, P), this.#z--, this.#z === 0 && (this.#De = !1);
  }
  /**
   * Whether this frame is not the one that follows the last one seen.
   *
   * Firefox counters carry their own discontinuity signal and wall-clock
   * cadence. The coarse media clock still guards the path: a forward
   * media-time jump that keeps painting smoothly (MSE splice, live gap)
   * is exactly the discontinuity VideoFrames cannot see.
   */
  #$t(e, i) {
    const t = e.mediaTime - this.#J;
    return i || e.mozTiming?.discontinuity === !0 || t < 0 || t > Ie;
  }
  #W() {
    this.#S = T, this.#Re = T, this.#ce = 0, this.#$ = !1, this.#r?.reset();
  }
  /** Detect the pulldown phase of the frame being filtered on the GPU. */
  #Ei() {
    const { prev: e, cur: i, next: t } = this.#ii(!1), s = this.#A[e], r = this.#A[i], o = this.#A[t];
    if (!s || !r || !o) return;
    const h = this.#T?.topFieldFirst !== !1 ? 0 : 1;
    this.#r?.detect(r, o, h), this.#r?.measureComb(s, r, h);
  }
  /**
   * Read back the previous frame's phase if it has arrived, and advance it
   * to the frame being filtered. The run is not advanced: only the GPU
   * counts observed frames.
   */
  #wi() {
    const e = this.#r?.poll() ?? null;
    e !== null && (this.#Re = e, this.#ce = e.age), this.#ce++;
    const { phase: i, run: t } = this.#Re;
    i === 0 || this.#ce > Math.ceil(I * Math.max(1, this.#e.playbackRate)) ? this.#S = T : this.#S = {
      phase: (i - 1 + this.#ce) % I + 1,
      run: t
    };
  }
  #bi(e) {
    const i = [], t = this.#r?.metrics ?? new Float32Array(0);
    for (let r = 0; r < E.phase; r++) {
      const o = t[r * 4] ?? 0, h = t[r * 4 + 1] ?? 0, A = t[r * 4 + 2] ?? 0, l = t[r * 4 + 3] ?? 0;
      i.push(
        `${o.toFixed(3)},${h.toString().padStart(4)},${A.toFixed(3)},${l.toFixed(4)}`
      );
    }
    const s = this.#Je.map((r, o) => `${o === 0 ? "-" : o}:${r}`).join(" ");
    return `frame=${e} phase=${this.#S.phase} run=${this.#S.run} known=${this.#Re.phase}/${this.#Re.run} age=${this.#ce} ${this.#$ ? "film" : "video"} period=${this.#y.toFixed(3)}
${i.join(" ")}
${s} dropped:${this.#pt}`;
  }
  /**
   * A timestamp taken on `origin`'s clock, expressed on this realm's.
   *
   * `performance.timeOrigin` is defined against the same moment in every
   * realm, so the difference between two origins is the whole of the
   * conversion between their clocks (W3C HR-Time 1.2). The origins are
   * subtracted from one another before the timestamp is added: they are the
   * large numbers, their difference is not, and doing it the other way round
   * would spend the precision the schedule is measured in.
   */
  #yt(e, i) {
    const t = i - performance.timeOrigin;
    return Number.isFinite(t) && t !== 0 ? e + t : e;
  }
  /**
   * When this frame reaches the screen, on the clock this renderer draws by.
   *
   * requestVideoFrameCallback()'s display time is what holds the schedule on
   * the refresh grid, so it is preferred wherever it is usable -- including
   * across realms, since #localTime converts it exactly. It is not always
   * usable: 0 and NaN have both been reported, an origin may be missing, and
   * a time that cannot belong to this frame is worse than no time at all.
   * Those fall back to the moment the frame was taken in hand, which is this
   * renderer's own clock and always valid.
   */
  #gi(e, i) {
    const t = e.expectedDisplayTime;
    if (!Number.isFinite(t) || t <= 0 || !Number.isFinite(e.timeOrigin)) return i;
    const s = this.#yt(t, e.timeOrigin), r = Ve * Math.max(this.#M, this.#y);
    return s < i - r || s > i + r ? i : s;
  }
  #xi = (e, i) => {
    if (!this.#x || this.#U) return;
    this.#_t();
    const t = this.#yt(e, i.timeOrigin), { frame: s, ...r } = i;
    this.#ve = s ?? this.#e;
    try {
      this.#Ti(t, r, s);
    } finally {
      this.#ve = this.#e;
    }
    this.#Xe();
  };
  /**
   * Take a frame from either acquisition path into the selected renderer.
   * `now` is the ingestion time on this realm's clock.
   */
  #Ti(e, i, t) {
    if (this.#v === "active") {
      this.#pi(e, i, t);
      return;
    }
    this.#v !== "starting" && this.#st(e, i);
  }
  /**
   * @internal Feed Worker input through the same history and rendering decisions
   * as main-thread input. `now` is the ingestion time on the Worker's clock.
   * The metadata's display time stays on the page's clock and is converted
   * using the accompanying timeOrigin.
   */
  ingestExternalFrame(e, i, t) {
    this.#ve = t;
    try {
      this.#st(e, i);
    } finally {
      this.#ve = this.#e;
    }
  }
  /** Take one input into the shared history and decide its YADIF or IVTC presentation. */
  #st(e, i) {
    const t = this.#ae;
    if (this.#se(t) && (this.#yi(i.mediaTime), !!this.#se(t) && i.width > 0 && i.height > 0)) {
      let s = !1;
      if (!this.#Be && this.#e.seeking) {
        const c = this.#e.buffered, v = this.#y >= Q ? this.#y / 1e3 : U / 1e3;
        for (let w = 0; w < c.length; w++)
          if (i.mediaTime >= c.start(w) && i.mediaTime < c.end(w) && Math.abs(i.mediaTime - this.#e.currentTime) <= v) {
            s = !0;
            break;
          }
      }
      if (s && (this.#Be = !0), (this.#D === 0 || this.#C === 0) && this.#si(i.width, i.height), !this.#se(t)) return;
      if (this.#T && !this.#T.interlaced) {
        const c = performance.now();
        this.#Jt(c), this.#je = c;
        const v = this.#$t(i, s);
        v && this.#Q(), this.#Kt(i.presentedFrames, v), this.#J = i.mediaTime, this.#Qe = i.presentedFrames, this.#Si(), this.#we += performance.now() - c, this.#te++, this.#le++, this.#ei(c);
        return;
      }
      const r = i.mediaTime - this.#J, o = i.mozTiming, h = this.#$t(i, s);
      h && (this.#Q(), this.#g = 0, this.#y = 0, this.#B.discontinuities++, this.#P(), this.#W());
      const A = this.#Kt(i.presentedFrames, h);
      if (this.#g > 0 && i.mediaTime === this.#J && (!o || i.presentedFrames === this.#Qe))
        return;
      const l = this.#z === _ && !this.#De;
      if (!h && !l) {
        const c = o?.periodMs ?? 0;
        c > 0 ? this.#Qt(
          c * (this.#e.playbackRate || 1) / 1e3,
          1
        ) : this.#g > 0 && r > 0 && this.#Qt(r, A + 1);
      }
      const a = this.#J;
      this.#J = i.mediaTime, this.#Qe = i.presentedFrames;
      const f = performance.now();
      this.#Jt(f), this.#je = f;
      const d = performance.now(), u = this.#Ht(!1);
      if (this.#ti(), this.#k && !this.#ue && !this.#r)
        try {
          this.#Gt();
        } catch (c) {
          this.#et(
            `film detector unavailable: ${c instanceof Error ? c.message : String(c)}`
          );
        }
      if (!this.#se(t)) {
        this.#G || this.#it(u);
        return;
      }
      if (this.#k && !this.#ue) {
        if (this.#g === b && A === 0)
          try {
            this.#wi(), this.#Ei(), this.#Vt(i.mediaTime);
          } catch (c) {
            this.#et(
              `film detection failed: ${c instanceof Error ? c.message : String(c)}`
            );
          }
        else if (A > 0 && this.#g === b && this.#X !== null) {
          this.#W(), this.#z !== _ && (this.#z = _, this.#De = !0);
          try {
            this.#Vt(a + j);
          } catch (c) {
            this.#et(
              `film detection failed: ${c instanceof Error ? c.message : String(c)}`
            );
          }
        } else
          this.#W();
        this.#Je[this.#S.phase] = (this.#Je[this.#S.phase] ?? 0) + 1, this.#$ = this.#S.phase !== 0 && this.#S.run >= P, this.#$ && this.#z === 0 && (this.#X = {
          mediaTime: i.mediaTime,
          phase: this.#S.phase
        }), this.#V && (this.#Ut = this.#bi(i.presentedFrames));
      }
      if (!this.#se(t)) {
        this.#G || this.#it(u);
        return;
      }
      const p = this.#gi(i, e) + this.#M;
      if (this.#$)
        if (this.#rt()) {
          const c = this.#S.phase;
          if (c === X)
            this.#pt++, this.#H++;
          else {
            const v = this.#y * I / $e, w = this.#Rt(1, e, v), x = Ye[c] ?? 0, Ae = w || this.#N === null ? p + v : p + x * this.#y;
            this.#nt(
              "film",
              !1,
              this.#Ft("film", Ae, v),
              v
            );
          }
        } else
          this.#re(!1, !1, null);
      else if (this.#K && this.#rt()) {
        const c = this.#y / 2, w = this.#Rt(2, e, c) || this.#N === null ? p + c * 2 : p, x = this.#Ft("field", w, c);
        this.#nt("field", !1, x, c), this.#nt("field", !0, x + c, c);
      } else if (this.#rt()) {
        const c = this.#y, w = this.#Rt(1, e, c) || this.#N === null ? p + c : p;
        this.#nt(
          "frame",
          !1,
          this.#Ft("frame", w, c),
          c
        ) || (this.#B.late++, this.#re(!1, !1, null));
      } else
        this.#B.late += this.#s.length, this.#P(), this.#re(!1, !1, null);
      this.#ge = Math.max(
        this.#ge,
        this.#s.length
      ), this.#it(u), this.#we += performance.now() - d, this.#te++, this.#ei(f);
    }
  }
  #se(e) {
    return !this.#G && this.#x && e === this.#ae;
  }
  #yi(e) {
    const i = this.#ae;
    let t;
    for (let o = this.#pe.length - 1; o >= 0; o--) {
      const h = this.#pe[o];
      if (h.start <= e + 1e-6) {
        t = h;
        break;
      }
    }
    if (t?.codedSize && (t.codedSize.width !== this.#D || t.codedSize.height !== this.#C) && this.#si(t.codedSize.width, t.codedSize.height), !this.#se(i)) return;
    const s = t?.scan;
    if (!s || this.#T?.interlaced === s.interlaced && this.#T.topFieldFirst === s.topFieldFirst)
      return;
    const r = this.#T?.interlaced;
    this.#T = s, this.#X === null && (this.#g = 0), this.#P(), this.#Se() && (r !== s.interlaced && this.#X === null && (this.#y = 0), s.interlaced && (this.#F || this.#v === "main") ? this.#ze() : this.#Dt(), this.#W(), s.interlaced && r === !1 && this.#X !== null && (this.#z = _, this.#De = !1));
  }
  /**
   * Whether pictures are being filtered ahead of time and queued, rather than
   * drawn as their frame arrives.
   *
   * A picture for every frame has nothing to schedule -- there is one of them
   * and it goes up now -- and neither has a filter that has yet to see two
   * frames go by, since until then there is no idea how long a frame lasts.
   */
  #rt() {
    return this.#wt && this.#y > 0 && this.#h.length === y;
  }
  /**
   * How long a frame lasts in wall time, kept as a smoothed estimate.
   *
   * Taken from the frames themselves rather than from a frame rate nobody
   * reports, and in wall time, so a rate other than 1 moves the fields with
   * it. A frame the callback never saw makes the step between two of them a
   * whole multiple of the period, and dividing that back out matters: taken
   * at face value, one missed frame would put every field of the next one
   * half a frame late and hold the picture through a refresh it should have
   * moved in.
   */
  #Qt(e, i) {
    const s = e * 1e3 / (this.#e.playbackRate || 1) / i;
    s < Q || s > U || (this.#y = this.#y > 0 && s > this.#y * Xe ? this.#y + (s - this.#y) * Ne : s);
  }
  /**
   * Filter one field into an output texture and put it in the queue.
   *
   * The three frames the filter reads are only the right three between one
   * frame arriving and the next, so both fields of a frame are built here and
   * held as pictures. What is queued after that is a copy waiting for a
   * moment, which no later frame can take away.
   */
  #nt(e, i, t, s) {
    const r = this.#Zt();
    if (r === null) return !1;
    const o = this.#h[r];
    if (!o) return !1;
    for (this.#c = r; this.#s.length > 0 && this.#s[0]?.slot === r; )
      this.#s.shift(), this.#B.late++;
    this.#re(!1, i, o.framebuffer);
    const h = {
      slot: r,
      at: t,
      duration: s,
      cadence: e,
      phase: e === "film" ? this.#S.phase : e === "field" ? i ? 2 : 1 : 0,
      droppedBefore: this.#H
    };
    return this.#H = 0, this.#s.push(h), this.#N = h, !0;
  }
  /**
   * When a picture goes up: one duration after the last one of its cadence,
   * nudged towards `ideal` by a fraction of the gap so that the schedule
   * follows the clock without a picture ever moving across a refresh. It
   * restarts from `ideal` when the gap has grown to a whole picture or the
   * cadence has changed. (otya)
   */
  #Ft(e, i, t) {
    if (!(t > 0)) return i;
    const s = this.#N;
    if (s !== null && s.cadence === e) {
      const r = s.at + s.duration, o = i - r;
      if (Math.abs(o) < t) {
        const h = Math.max(
          -Z,
          Math.min(Z, o * ze)
        );
        return r + h;
      }
    }
    s !== null && this.#B.resynced++;
    for (let r = this.#s.at(-1); r && r.at >= i; )
      this.#s.pop(), this.#B.late++, r = this.#s.at(-1);
    return i;
  }
  /** Make room without treating ordinary capacity pressure as clock divergence. */
  #Rt(e, i, t) {
    const s = this.#s.at(-1), r = (z + 1) * Math.max(this.#M, t);
    if (s && s.at - i > r)
      return this.#P(), this.#B.queueResetted++, !0;
    const o = Math.max(
      0,
      this.#s.length + e - z
    );
    let h = 0, A = 0;
    for (; A < o; ) {
      const l = this.#s.shift();
      if (!l) break;
      h += l.duration, A++;
    }
    for (const l of this.#s) l.at -= h;
    return this.#B.late += A, !1;
  }
  /** Select an output whose pixels are not still represented by the canvas or queue. */
  #Zt() {
    const e = this.#a?.kind === "texture" ? this.#a.texture : null, i = new Set(this.#s.map(({ slot: s }) => s));
    for (let s = 1; s <= y; s++) {
      const r = (this.#c + s) % y, o = this.#h[r];
      if (o && o.texture !== e && !i.has(r))
        return r;
    }
    const t = this.#s[0];
    if (t) {
      const s = this.#h[t.slot];
      if (s && s.texture !== e) return t.slot;
    }
    return null;
  }
  /** The loop that puts filtered fields up, and the only thing that draws. */
  #ze() {
    this.#l === null && (!this.#x || this.#U || (this.#I = 0, this.#l = this.#Ce(this.#Mt)));
  }
  #Dt() {
    this.#ht(this.#l), this.#l = null, this.#P();
  }
  #Mt = (e) => {
    if (this.#l = null, !this.#x || this.#U) return;
    this.#Fi(e);
    const i = this.#ae;
    this.#o.flush(e), this.#se(i) && (this.#v === "main" && this.#Di(this.#_, e), this.#l = this.#Ce(this.#Mt));
  };
  /**
   * Fit a grid of refreshes (period and phase) to the animation frames. rAF
   * timestamps wander by a millisecond or so, which is more than the
   * nearest-refresh decision in #present can take; the grid is what it
   * compares against. A frame far off the grid restarts it. (otya)
   */
  #Fi(e) {
    const i = e - this.#I;
    this.#I = e;
    const t = Math.max(1, Math.round(i / this.#M)), s = this.#_ + t * this.#M, r = e - s;
    if (this.#_ === 0 || i <= 0 || i > U || Math.abs(r) > this.#M / 4) {
      i >= 1 && i <= U && (this.#M = i), this.#_ = e;
      return;
    }
    this.#M += r / t * We, this.#_ = s + r * He;
  }
  /**
   * Where animation frames come from, and the clock their timestamps carry.
   *
   * For Worker rendering it is the host the Worker entry supplied, whose
   * frames are already this realm's. Otherwise it is the window of the
   * document the canvas is in, which is the window that composites it -- and
   * which a document picture-in-picture window becomes by adopting the
   * element. The element is consulted as well, because the two move together
   * and either may be read first while a move is in progress.
   */
  #Yt() {
    const e = this.#F;
    if (e)
      return { frames: e, origin: performance.timeOrigin };
    const i = this.#n.ownerDocument?.defaultView ?? this.#e.ownerDocument?.defaultView ?? null;
    return i === null ? { frames: qe, origin: performance.timeOrigin } : { frames: i, origin: i.performance.timeOrigin };
  }
  /**
   * Ask the current source for one frame, on this module's clock.
   *
   * An animation frame is timestamped against the clock of the window that
   * served it, and after an adoption that is not the clock the presentation
   * deadlines are on. The conversion belongs to the request rather than to
   * the callback: the source that was asked is the source that answers, so
   * the origin captured here is the right one however often the owner moves.
   */
  #Ce(e) {
    const { frames: i, origin: t } = this.#Yt(), s = i.requestAnimationFrame(
      (r) => e(this.#yt(r, t))
    );
    return { frames: i, handle: s };
  }
  /** Cancel a pending animation frame through the source that issued it. */
  #ht(e) {
    e?.frames.cancelAnimationFrame(e.handle);
  }
  /**
   * Follow the window that composites the canvas.
   *
   * A request already outstanding on the previous window is not merely late.
   * A window that has gone hidden serves no animation frames at all, so
   * waiting for that callback to notice the move waits for something that
   * will not happen; and cancelling it anywhere but on that same window
   * leaves it outstanding. Every other thing still being observed -- a frame
   * arriving, a layout, the old window saying it is going away -- re-points
   * both requests instead.
   *
   * Nothing queued moves: presentation deadlines are on this module's clock,
   * which no adoption changes. Only the refresh grid starts again, because a
   * grid describes one compositor and this is a different one.
   */
  #_t() {
    if (this.#F) return;
    this.#Ri();
    const { frames: e } = this.#Yt(), i = this.#l !== null && this.#l.frames !== e, t = this.#f !== null && this.#f.frames !== e;
    !i && !t || (this.#I = 0, i && (this.#ht(this.#l), this.#l = this.#Ce(this.#Mt)), t && (this.#ht(this.#f), this.#f = this.#Ce(this.#Ct)));
  }
  /** Watch the current document for visibility changes and DOM adoption. */
  #Ri() {
    const e = this.#F ? null : this.#n.ownerDocument ?? null;
    e !== this.#p && (this.#p?.removeEventListener(
      "visibilitychange",
      this.#St
    ), this.#p = e, e?.addEventListener("visibilitychange", this.#St), this.#R?.disconnect(), e && this.#R?.observe(e, { childList: !0, subtree: !0 }));
  }
  #St = () => {
    this.#G || this.#_t();
  };
  /** Deliver faster-playback captures even when a Worker owns the drawing loop. */
  #ot() {
    this.#F || this.#f !== null || !this.#o.captureDriven || !this.#x || this.#U || (this.#f = this.#Ce(this.#Ct));
  }
  /** Cancel the page's pending capture delivery. */
  #jt() {
    this.#ht(this.#f), this.#f = null;
  }
  /** Flush captured pictures on the refresh that will present them. */
  #Ct = (e) => {
    if (this.#f = null, !this.#x || this.#U) return;
    const i = this.#ae;
    this.#o.flush(e), this.#se(i) && this.#o.captureDriven && (this.#f = this.#Ce(this.#Ct));
  };
  /**
   * Put up whichever filtered field belongs on the screen next.
   *
   * What is drawn during an animation frame reaches the screen at the composite
   * after it, so that is the moment being filled, and a field goes up at
   * whichever composite falls nearest the moment it stands for -- half a
   * refresh either side of it. Where two of them have come due since the last
   * one, only the newer is shown: a screen has one picture per refresh, and
   * the older of the two is a moment the viewer should already be past.
   *
   * Near the half-refresh boundary a picture goes the way the last one went,
   * so that the slip a cadence the refresh does not divide into must make
   * every so often happens once rather than flapping.
   */
  #Di(e, i) {
    const t = this.#M / 2, s = (A) => {
      const l = A.at + this.#Pt(A) - e;
      return l <= t - Y ? !0 : l > t + Y ? !1 : this.#Ve > 0;
    };
    for (; this.#s[1] && s(this.#s[1]); )
      this.#B.late++, this.#s.shift();
    const r = this.#s[0];
    if (!r || !s(r)) {
      r && this.#Mi(r, e);
      return;
    }
    this.#s.shift(), this.#Ve = r.at + this.#Pt(r) - e, this.#oe = r;
    const o = performance.now(), h = this.#Ht(!0);
    this.#qt(r.slot), this.#it(h), this.#be += performance.now() - o, this.#le++, this.#V && this.#_i(r, i), this.#he = i;
  }
  /** How late a picture goes up: one picture, when the pictures after it are made. */
  #Pt(e) {
    return this.#O?.wants(e.cadence) ? e.duration : 0;
  }
  /**
   * Put up a picture between the last one and the next, at the moment this
   * refresh shows. Nothing is drawn where the two are not neighbours: a new
   * cadence, a gap, or a moment outside them.
   */
  #Mi(e, i) {
    const t = this.#O, s = this.#oe;
    if (!t || !s || this.#F || s.cadence !== e.cadence || !t.wants(e.cadence))
      return;
    const r = this.#h[s.slot], o = this.#h[e.slot], h = this.#a;
    if (!r || !o || h?.kind !== "texture" || h.texture !== r.texture)
      return;
    const A = e.at - s.at;
    if (A <= 0 || A > s.duration * 1.5) return;
    const l = (i - this.#Pt(s) - s.at) / A;
    if (l <= 0 || l >= 1) return;
    const a = this.#t, f = performance.now(), d = this.#Pe ? this.#oi() : null, u = d?.framebuffer ?? null;
    let m = !1;
    try {
      (this.#Y?.previous !== s || this.#Y.next !== e) && (t.pair(
        a,
        r.texture,
        o.texture,
        this.#D,
        this.#C
      ), this.#Y = { previous: s, next: e }), a.bindFramebuffer(a.FRAMEBUFFER, u), m = t.draw(a, l, this.#D, this.#C, u);
    } catch (p) {
      console.warn("yadif: the interpolator failed", p), this.#O = null, this.#Y = null;
    }
    m && (d && this.#Bt(d.texture, !1), this.#Z(!0), this.#Ae++, this.#be += performance.now() - f, this.#le++);
  }
  /** Preserve upstream's opt-in presentation timing log in either renderer. */
  #_i(e, i) {
    const t = this.#he === 0 ? 0 : i - this.#he, s = t / this.#M, r = e.cadence === "film" ? `phase ${e.phase}` : e.cadence === "field" ? `field ${e.phase}` : "frame", o = e.phase === 0 ? "duplicate" : `phase ${X}`, h = e.droppedBefore > 0 ? `, ${o} dropped before it` + (e.droppedBefore > 1 ? ` (${e.droppedBefore})` : "") : "";
    console.log(
      `yadif: +${t.toFixed(2)} ms (${s.toFixed(2)} refreshes) ${e.cadence} ${r}, due ${(e.at - i).toFixed(2)} ms${h}`
    );
  }
  /** Copy one of the filtered pictures onto the canvas. */
  #qt(e) {
    const i = this.#h[e];
    i && this.#At(i.texture);
  }
  /** Put a progressive frame through unchanged, keeping one display surface. */
  #Si() {
    this.#ti();
    const e = this.#A[this.#L];
    e && this.#At(e, !0), this.#X === null && (this.#g = 0);
  }
  /** Apply visibility on the page; a Worker reports only the desired state. */
  #Z(e) {
    if (this.#F) {
      this.#F.onVisibility(e);
      return;
    }
    this.#n.style.visibility = e ? "visible" : "hidden";
  }
  #At(e, i = !1, t = !0) {
    this.#Bt(e, i), this.#a = { kind: "texture", texture: e, flip: i }, this.#Z(!0), t && this.#Ae++;
  }
  /** Put a texture onto the canvas: through the scaler, or copied as it is. */
  #Bt(e, i) {
    const t = this.#t, s = this.#j, r = this.#Pe;
    if (s && r) {
      t.bindFramebuffer(t.FRAMEBUFFER, null);
      let o = !1;
      try {
        o = s.draw(
          t,
          e,
          i,
          this.#D,
          this.#C,
          r.width,
          r.height
        );
      } catch (h) {
        console.warn(
          "yadif: the scaler failed; showing pictures as they are",
          h
        );
      }
      if (o) return;
      this.#hi();
    }
    t.bindFramebuffer(t.FRAMEBUFFER, null), t.useProgram(this.#b), t.activeTexture(t.TEXTURE0), t.bindTexture(t.TEXTURE_2D, e), t.uniform1i(this.#E, 0), t.uniform1i(this.#w, i ? 1 : 0), t.viewport(0, 0, this.#D, this.#C), t.drawArrays(t.TRIANGLES, 0, 3);
  }
  /**
   * Account for the frames between this one and the last one seen.
   *
   * There is no event for a frame the callback was not run for; the only sign
   * of one is that the count of frames the compositor has taken went up by
   * more than one. Frames thrown away either side of a discontinuity are not
   * counted: the held frames were being dropped anyway, and a seek presents
   * what it passes over.
   *
   * Returns how many frames were missed between the last one and this one.
   */
  #Kt(e, i) {
    let t = 0;
    return this.#Ie !== 0 && !i && (t = Math.max(0, e - this.#Ie - 1), this.#B.missed += t), this.#Ie = e, t;
  }
  /**
   * Frames stopped arriving for a while -- a pause, a stall, a tab in the
   * background -- and a rate averaged over time nothing was asked of the
   * filter says nothing about it. Begin the interval at this frame.
   */
  #Jt(e) {
    e - this.#je <= $ || (this.#qe = e, this.#te = 0, this.#we = 0, this.#le = 0, this.#be = 0, this.#ge = 0, this.#Ae = 0, this.#Ne = 0, this.#ye = 0, this.#Oe = 0, this.#Fe = 0);
  }
  #ei(e) {
    const i = e - this.#qe;
    if (i < $) return;
    const t = this.#rt() && (this.#K || this.#$ || (this.#O?.wants("frame") ?? !1)) ? this.#le : this.#te, s = this.#te ? (this.#we + this.#be) / this.#te : 0;
    let r;
    this.#xe != null && (r = 0, this.#ye !== 0 && (r += this.#Ne / 1e6 / this.#ye), this.#Fe !== 0 && (r += this.#Oe / 1e6 / this.#Fe / 2));
    const o = {
      ...this.#B,
      // The element's own count of what its decoder could not keep up with,
      // which is the machine being behind rather than this filter.
      dropped: this.#e.getVideoPlaybackQuality?.().droppedVideoFrames ?? 0,
      fps: t * 1e3 / i,
      frameMs: s,
      maxQueuedFields: this.#ge,
      outputFps: this.#Ae * 1e3 / i,
      gpuMs: r,
      film: this.#$,
      filmError: this.#ue
    };
    this.dispatchEvent(new CustomEvent("stats", { detail: o })), this.#ct?.(o), this.#qe = e, this.#te = 0, this.#we = 0, this.#le = 0, this.#be = 0, this.#ge = 0, this.#Ae = 0, this.#Ne = 0, this.#ye = 0, this.#Oe = 0, this.#Fe = 0;
  }
  /** Take the newest frame into the ring. */
  #ti() {
    const e = this.#t;
    this.#L = (this.#L + 1) % b, e.bindTexture(e.TEXTURE_2D, this.#A[this.#L] ?? null), e.texImage2D(
      e.TEXTURE_2D,
      0,
      e.RGBA,
      e.RGBA,
      e.UNSIGNED_BYTE,
      this.#ve
    ), this.#g = Math.min(this.#g + 1, b);
  }
  /**
   * Filter one frame, onto the canvas or into an output texture.
   *
   * A null `target` is the canvas itself, which is where the picture goes when
   * there is one per frame and nothing to schedule. An output framebuffer is a
   * field being kept for its moment.
   *
   * `second` asks for the frame's other field: the same three frames filtered
   * the other way round, keeping the field that came second and rebuilding
   * the first. The shader takes the pair of frames the missing line sits
   * between from the parity, so this is the whole of it.
   *
   * With `film` on, the shader is also given the field metrics, and puts a
   * film frame back together rather than filtering it.
   */
  #re(e, i, t, s = !0) {
    if (this.#g === 0 || this.#U) return;
    const r = t === null && this.#Pe ? this.#oi() : null, o = t === null;
    r && (t = r.framebuffer), s && (this.#g === b && !e ? this.#B.filtered++ : this.#B.degraded++);
    const h = this.#t, { prev: A, cur: l, next: a } = this.#ii(e);
    h.bindFramebuffer(h.FRAMEBUFFER, t), h.useProgram(this.#d);
    for (const [p, c] of [A, l, a].entries())
      h.activeTexture(h.TEXTURE0 + p), h.bindTexture(h.TEXTURE_2D, this.#A[c] ?? null);
    h.uniform1i(this.#u.prev, 0), h.uniform1i(this.#u.cur, 1), h.uniform1i(this.#u.next, 2);
    const f = this.#k ? this.#r?.texture ?? null : null, d = this.#k ? this.#r?.combTexture ?? null : null, u = f !== null && d !== null;
    f !== null && d !== null && (h.activeTexture(h.TEXTURE0 + 3), h.bindTexture(h.TEXTURE_2D, f), h.uniform1i(this.#u.fieldMetrics, 3), h.activeTexture(h.TEXTURE0 + 4), h.bindTexture(h.TEXTURE_2D, d), h.uniform1i(this.#u.comb, 4)), h.uniform2i(this.#u.size, this.#D, this.#C);
    const m = this.#It ? 0 : 1;
    h.uniform1i(this.#u.parity, i ? 1 - m : m), h.uniform1i(this.#u.tff, this.#It ? 1 : 0), h.uniform1i(this.#u.second, i ? 1 : 0), h.uniform1i(this.#u.spatialCheck, this.#me ? 1 : 0), h.uniform1i(this.#u.debug, this.#V ? 1 : 0), h.uniform1i(this.#u.film, u ? 1 : 0), h.uniform1i(this.#u.phase, this.#S.phase), h.viewport(0, 0, this.#D, this.#C), h.drawArrays(h.TRIANGLES, 0, 3), this.#V && u && this.#vi(this.#Ut, 0, 90), r && this.#Bt(r.texture, !1), o && (this.#a = { kind: "yadif", flush: e, second: i }, this.#Z(!0), s && this.#Ae++);
  }
  #ii(e) {
    const i = (t) => (this.#L + b - t) % b;
    return this.#g === 1 ? { prev: this.#L, cur: this.#L, next: this.#L } : e ? { prev: i(1), cur: this.#L, next: this.#L } : this.#g === 2 ? { prev: i(1), cur: i(1), next: this.#L } : { prev: i(2), cur: i(1), next: this.#L };
  }
  /**
   * Put the canvas exactly where the element's picture is.
   *
   * The buffer holds coded pixels and is stretched across a box of the shape
   * the picture is meant to be seen in, which is what applies the sample
   * aspect ratio -- the same stretch the element does with its own picture.
   * The box itself is the picture's, not the element's: a media element fits
   * its picture inside its box and this has to land on top of that, so the fit
   * is worked out again here. It assumes the element's `object-fit` is the
   * `contain` it is by default.
   */
  #We() {
    if (this.#_t(), !this.#de) return;
    const e = this.#e, i = e.videoWidth, t = e.videoHeight;
    if (i === 0 || t === 0) return;
    const s = Math.min(
      e.offsetWidth / i,
      e.offsetHeight / t
    ), r = i * s, o = t * s;
    this.#n.style.left = `${e.offsetLeft + (e.offsetWidth - r) / 2}px`, this.#n.style.top = `${e.offsetTop + (e.offsetHeight - o) / 2}px`, this.#n.style.width = `${r}px`, this.#n.style.height = `${o}px`;
  }
  #si(e, i) {
    const t = this.#t;
    this.#D = e, this.#C = i, this.#g = 0, this.#Q(), this.#a = null, this.#at(), this.#kt(), this.#P(), this.#We();
    for (const s of this.#A) t.deleteTexture(s);
    this.#A = [];
    for (let s = 0; s < b; s++) {
      const r = t.createTexture();
      t.bindTexture(t.TEXTURE_2D, r), t.texParameteri(t.TEXTURE_2D, t.TEXTURE_MIN_FILTER, t.NEAREST), t.texParameteri(t.TEXTURE_2D, t.TEXTURE_MAG_FILTER, t.NEAREST), t.texParameteri(t.TEXTURE_2D, t.TEXTURE_WRAP_S, t.CLAMP_TO_EDGE), t.texParameteri(t.TEXTURE_2D, t.TEXTURE_WRAP_T, t.CLAMP_TO_EDGE), t.texImage2D(
        t.TEXTURE_2D,
        0,
        t.RGBA,
        e,
        i,
        0,
        t.RGBA,
        t.UNSIGNED_BYTE,
        null
      ), this.#A.push(r);
    }
    this.#He(), this.#wt && this.#ri(), this.#r?.resize(e, i), this.#Se();
  }
  /**
   * Somewhere to keep a filtered field until its moment comes.
   *
   * A frame's worth of texture each, so they exist only while a picture is
   * being shown for every field. Where a framebuffer will not take one -- an
   * implementation that will not render to RGBA8, or memory it will not find
   * -- the whole lot goes and the fields are drawn as their frames arrive,
   * which is the timing this replaces but is still a picture.
   */
  #ri() {
    const e = this.#t;
    if (!(this.#h.length === y || this.#D === 0)) {
      this.#He();
      for (let i = 0; i < y; i++) {
        const t = e.createTexture();
        e.bindTexture(e.TEXTURE_2D, t), e.texParameteri(e.TEXTURE_2D, e.TEXTURE_MIN_FILTER, e.NEAREST), e.texParameteri(e.TEXTURE_2D, e.TEXTURE_MAG_FILTER, e.NEAREST), e.texParameteri(e.TEXTURE_2D, e.TEXTURE_WRAP_S, e.CLAMP_TO_EDGE), e.texParameteri(e.TEXTURE_2D, e.TEXTURE_WRAP_T, e.CLAMP_TO_EDGE), e.texImage2D(
          e.TEXTURE_2D,
          0,
          e.RGBA,
          this.#D,
          this.#C,
          0,
          e.RGBA,
          e.UNSIGNED_BYTE,
          null
        );
        const s = e.createFramebuffer();
        e.bindFramebuffer(e.FRAMEBUFFER, s), e.framebufferTexture2D(
          e.FRAMEBUFFER,
          e.COLOR_ATTACHMENT0,
          e.TEXTURE_2D,
          t,
          0
        );
        const r = e.checkFramebufferStatus(e.FRAMEBUFFER) === e.FRAMEBUFFER_COMPLETE;
        if (e.bindFramebuffer(e.FRAMEBUFFER, null), !r) {
          e.deleteFramebuffer(s), e.deleteTexture(t), this.#He();
          return;
        }
        this.#h.push({ texture: t, framebuffer: s });
      }
      this.#c = y - 1;
    }
  }
  #He() {
    const e = this.#t, i = this.#a?.kind === "texture" ? this.#a.texture : null;
    this.#h.some((t) => t.texture === i) && (this.#a = null);
    for (const { texture: t, framebuffer: s } of this.#h)
      e.deleteFramebuffer(s), e.deleteTexture(t);
    this.#h = [], this.#P();
  }
  /**
   * Wrap the element in a `<div>` of this one's own and put the canvas over
   * it. The wrapper is what the canvas is positioned against; moving the
   * element out of the tree and back within the one task leaves playback
   * alone, which is what makes turning this on mid-stream free.
   */
  #Ci() {
    if (this.#de) return;
    const e = this.#e.parentElement;
    if (!e) return;
    const i = document.createElement("div");
    i.style.cssText = "position:relative;display:inline-block;line-height:0;max-width:100%", e.insertBefore(i, this.#e), i.appendChild(this.#e), i.appendChild(this.#n), this.#de = i, this.#lt?.observe(this.#e);
    try {
      this.#$e?.observe(this.#n, {
        box: "device-pixel-content-box"
      });
    } catch {
      this.#$e?.observe(this.#n);
    }
    this.#We();
  }
  #Pi() {
    if (this.#F) return;
    const e = this.#de;
    this.#de = null, this.#lt?.disconnect(), this.#$e?.disconnect(), this.#n.remove(), e?.parentElement && (e.parentElement.insertBefore(this.#e, e), e.remove());
  }
  #ni = () => this.#We();
  /**
   * Size the canvas's buffer for what puts the pictures up: the picture's own
   * size for the copy, or whatever the scaler asks for. Resizing the buffer
   * clears it, so the last picture goes up again.
   */
  #kt() {
    const e = this.#D, i = this.#C;
    if (e === 0 || i === 0 || this.#U || this.#G) return;
    let t = null;
    if (this.#j && !this.#F && this.#v === "main" && this.#fe && this.#fe.width > 0 && this.#fe.height > 0)
      try {
        t = this.#j.size(
          this.#t,
          e,
          i,
          this.#fe.width,
          this.#fe.height
        );
      } catch (h) {
        console.warn(
          "yadif: the scaler failed; showing pictures as they are",
          h
        ), this.#j = null;
      }
    this.#Pe = t;
    const s = t ?? { width: e, height: i }, r = this.#i, o = r.width !== s.width || r.height !== s.height;
    o && (r.width = s.width, r.height = s.height), t || this.#at(), (o || t) && this.#Bi();
  }
  /** Put the picture up again, on a canvas that has just been cleared. */
  #Bi() {
    const e = this.#a;
    !this.#x || this.#U || !e || (e.kind === "texture" ? this.#At(e.texture, e.flip, !1) : this.#re(e.flush, e.second, null, !1));
  }
  /** Let go of the scaler that failed, and copy pictures as they are again. */
  #hi() {
    this.#j = null, this.#Pe = null, this.#at(), this.#i.width = this.#D, this.#i.height = this.#C;
  }
  /** The picture-sized texture the scaler reads, made when it is first wanted. */
  #oi() {
    if (this.#q) return this.#q;
    const e = this.#t, i = e.createTexture();
    e.bindTexture(e.TEXTURE_2D, i), e.texParameteri(e.TEXTURE_2D, e.TEXTURE_MIN_FILTER, e.NEAREST), e.texParameteri(e.TEXTURE_2D, e.TEXTURE_MAG_FILTER, e.NEAREST), e.texParameteri(e.TEXTURE_2D, e.TEXTURE_WRAP_S, e.CLAMP_TO_EDGE), e.texParameteri(e.TEXTURE_2D, e.TEXTURE_WRAP_T, e.CLAMP_TO_EDGE), e.texImage2D(
      e.TEXTURE_2D,
      0,
      e.RGBA,
      this.#D,
      this.#C,
      0,
      e.RGBA,
      e.UNSIGNED_BYTE,
      null
    );
    const t = e.createFramebuffer();
    e.bindFramebuffer(e.FRAMEBUFFER, t), e.framebufferTexture2D(
      e.FRAMEBUFFER,
      e.COLOR_ATTACHMENT0,
      e.TEXTURE_2D,
      i,
      0
    );
    const s = e.checkFramebufferStatus(e.FRAMEBUFFER) === e.FRAMEBUFFER_COMPLETE;
    return e.bindFramebuffer(e.FRAMEBUFFER, null), s ? (this.#q = { texture: i, framebuffer: t }, this.#q) : (e.deleteFramebuffer(t), e.deleteTexture(i), this.#hi(), null);
  }
  #at() {
    this.#q && (this.#t.deleteFramebuffer(this.#q.framebuffer), this.#t.deleteTexture(this.#q.texture), this.#q = null);
  }
  /** Forward a media event with the page's playback state that gives it meaning. */
  #Lt(e) {
    return !this.#m || this.#v === "main" ? !1 : (this.#m.postMessage({
      type: "event",
      name: e,
      video: this.#Tt()
    }), !0);
  }
  #Ai = () => {
    if (this.#Lt("emptied")) {
      this.#ie(), this.#Z(!1);
      return;
    }
    this.#g = 0, this.#J = 0, this.#Qe = 0, this.#P(), this.#Q(), this.#W(), this.#y = 0, this.#ai(), this.#a = null, this.#Z(!1);
  };
  #ai() {
    this.#B = {
      filtered: 0,
      missed: 0,
      degraded: 0,
      discontinuities: 0,
      resynced: 0,
      late: 0,
      queueResetted: 0
    }, this.#Je.fill(0), this.#pt = 0, this.#Ie = 0, this.#qe = 0, this.#je = 0, this.#te = 0, this.#we = 0, this.#le = 0, this.#be = 0, this.#ge = 0, this.#Ae = 0, this.#P(), this.#Ne = 0, this.#ye = 0, this.#Oe = 0, this.#Fe = 0;
  }
  /**
   * A new seek invalidates any destination frame remembered for the last one.
   */
  #li = () => {
    if (this.#Lt("seeking")) {
      this.#ie();
      return;
    }
    this.#Be = !1;
  };
  /**
   * Playback stopped, so the frame being held back goes up now. One picture,
   * whatever the rate: a still frame stands for a moment, and the moment is
   * the one the first field was taken at.
   */
  #ne = (e) => {
    if (e.type === "ratechange" && (this.#o.captureDriven ? this.#ot() : this.#jt()), (e.type === "pause" || e.type === "ended" || e.type === "seeked" || e.type === "ratechange") && this.#Lt(e.type)) {
      this.#ie();
      return;
    }
    if (this.#Q(), e.type === "seeked") {
      const t = this.#Be;
      if (this.#Be = !1, t) return;
      this.#g = 0, this.#P(), this.#W(), this.#a = null, this.#Z(!1);
      return;
    }
    const i = e.type === "ratechange";
    if (i && (this.#y = 0, this.#J = this.#e.currentTime), this.#P(), this.#x && this.#g > 0) {
      const t = this.#Zt(), s = t === null ? void 0 : this.#h[t];
      t !== null && s ? (this.#c = t, this.#re(!0, !1, s.framebuffer), this.#qt(t)) : this.#re(!0, !1, null);
    }
    i && (this.#g = 0, this.#Ie = 0, this.#W());
  };
  /**
   * A lost context takes the textures and the program with it. Rebuilding
   * them is possible, but a page that has lost its context has bigger
   * problems; getting out of the way leaves the element's own picture showing.
   */
  #ci = (e) => {
    if (e.preventDefault(), this.#F) {
      this.#F.onFailure("the deinterlacer WebGL context was lost");
      return;
    }
    this.#v !== "active" && (this.#U = !0, this.#xt("the deinterlacer WebGL context was lost"), this.stop());
  };
}
function q(n, e) {
  const i = n.createProgram(), t = K(n, n.VERTEX_SHADER, Ge), s = K(n, n.FRAGMENT_SHADER, e);
  if (n.attachShader(i, t), n.attachShader(i, s), n.linkProgram(i), n.deleteShader(t), n.deleteShader(s), !n.getProgramParameter(i, n.LINK_STATUS)) {
    const r = n.getProgramInfoLog(i);
    throw n.deleteProgram(i), new Error(
      `the deinterlacer failed to link: ${r ?? "no reason given"}`
    );
  }
  return i;
}
function K(n, e, i) {
  const t = n.createShader(e);
  if (!t) throw new Error("the deinterlacer could not create a shader");
  if (n.shaderSource(t, i), n.compileShader(t), !n.getShaderParameter(t, n.COMPILE_STATUS)) {
    const s = n.getShaderInfoLog(t);
    throw n.deleteShader(t), new Error(
      `the deinterlacer failed to compile: ${s ?? "no reason given"}`
    );
  }
  return t;
}
const J = "data:video/mp4;base64,AAAAHGZ0eXBpc281AAACAGlzbzVpc282bXA0MQAAAu9tb292AAAAbG12aGQAAAAAAAAAAAAAAAAAAAPoAAAAAAABAAABAAAAAAAAAAAAAAAAAQAAAAAAAAAAAAAAAAAAAAEAAAAAAAAAAAAAAAAAAEAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAACAAAB8nRyYWsAAABcdGtoZAAAAAMAAAAAAAAAAAAAAAEAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAQAAAAAAAAAAAAAAAAAAAAEAAAAAAAAAAAAAAAAAAEAAAAAFoAAABDgAAAAAAY5tZGlhAAAAIG1kaGQAAAAAAAAAAAAAAAAAAHUwAAAAAFXEAAAAAAAtaGRscgAAAAAAAAAAdmlkZQAAAAAAAAAAAAAAAFZpZGVvSGFuZGxlcgAAAAE5bWluZgAAABR2bWhkAAAAAQAAAAAAAAAAAAAAJGRpbmYAAAAcZHJlZgAAAAAAAAABAAAADHVybCAAAAABAAAA+XN0YmwAAACtc3RzZAAAAAAAAAABAAAAnWF2YzEAAAAAAAAAAQAAAAAAAAAAAAAAAAAAAAAFoAQ4AEgAAABIAAAAAAAAAAEVTGF2YzYxLjE5LjEwMSBsaWJ4MjY0AAAAAAAAAAAAAAAY//8AAAA3YXZjQwFkACn/4QAZZ2QAKazZQFoET94CIAAAfSAAHUwD4sWywAEAB2j5KBLLIsD9+PgAAAAAEHBhc3AAAAABAAAAAQAAABBzdHRzAAAAAAAAAAAAAAAQc3RzYwAAAAAAAAAAAAAAFHN0c3oAAAAAAAAAAAAAAAAAAAAQc3RjbwAAAAAAAAAAAAAAKG12ZXgAAAAgdHJleAAAAAAAAAABAAAAAQAAAAAAAAAAAAAAAAAAAGF1ZHRhAAAAWW1ldGEAAAAAAAAAIWhkbHIAAAAAAAAAAG1kaXJhcHBsAAAAAAAAAAAAAAAALGlsc3QAAAAkqXRvbwAAABxkYXRhAAAAAQAAAABMYXZmNjEuNy4xMDAAAACYbW9vZgAAABBtZmhkAAAAAAAAAAEAAACAdHJhZgAAABx0ZmhkAAIAOAAAAAEAAAPpAAAEJwEBAAAAAAAUdGZkdAEAAAAAAAAAAAAAAAAAAEh0cnVuAAAKBQAAAAYAAACgAgAAAAAABCcAAAfSAAAAQgAAE40AAAA/AAAH0gAAAgAAAAAAAAAARAAAA+kAAAG7AAAH0gAACK9tZGF0AAACrwYF//+r3EXpvebZSLeWLNgg2SPu73gyNjQgLSBjb3JlIDE2NCByMzEwOCAzMWUxOWY5IC0gSC4yNjQvTVBFRy00IEFWQyBjb2RlYyAtIENvcHlsZWZ0IDIwMDMtMjAyMyAtIGh0dHA6Ly93d3cudmlkZW9sYW4ub3JnL3gyNjQuaHRtbCAtIG9wdGlvbnM6IGNhYmFjPTEgcmVmPTQgZGVibG9jaz0xOjA6MCBhbmFseXNlPTB4MzoweDEzMyBtZT11bWggc3VibWU9MTAgcHN5PTEgcHN5X3JkPTEuMDA6MC4wMCBtaXhlZF9yZWY9MSBtZV9yYW5nZT0yNCBjaHJvbWFfbWU9MSB0cmVsbGlzPTIgOHg4ZGN0PTEgY3FtPTAgZGVhZHpvbmU9MjEsMTEgZmFzdF9wc2tpcD0xIGNocm9tYV9xcF9vZmZzZXQ9LTIgdGhyZWFkcz0xNSBsb29rYWhlYWRfdGhyZWFkcz0xIHNsaWNlZF90aHJlYWRzPTAgbnI9MCBkZWNpbWF0ZT0xIGludGVybGFjZWQ9dGZmIGJsdXJheV9jb21wYXQ9MCBjb25zdHJhaW5lZF9pbnRyYT0wIGJmcmFtZXM9MyBiX3B5cmFtaWQ9MiBiX2FkYXB0PTIgYl9iaWFzPTAgZGlyZWN0PTMgd2VpZ2h0Yj0xIG9wZW5fZ29wPTAgd2VpZ2h0cD0wIGtleWludD0zMCBrZXlpbnRfbWluPTMgc2NlbmVjdXQ9NDAgaW50cmFfcmVmcmVzaD0wIHJjX2xvb2thaGVhZD0zMCByYz1jcmYgbWJ0cmVlPTEgY3JmPTguMCBxY29tcD0wLjYwIHFwbWluPTAgcXBtYXg9NjkgcXBzdGVwPTQgaXBfcmF0aW89MS40MCBhcT0xOjEuMDAAgAAAAAUGAQEygAAAAWdliIICAj/+/76ivgU3edyfbbnP6kzu1BfFPXa9rMu/FCi/GMk76JT20AAAAwAAAwAAAwAAAwAAAwAAAwEJmrWZnq7KhXxVTgAAAwAAAwAAAwAABJ9gAAADAAAKtgAAAwAAAwCi4AAAAwAAHQgAAAMAAAiqAAADAAADA7EAAAMAAAMCCgAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAL+QAAAAUGAQEygAAAADVBmiIWQj/51kP//f3t2AAPsAAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAS8AAAAAUGAQEygAAAADJBnkETiEf/hv/80gAJcAAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAkIQAAAAUGAQEygAAAAfMBnmCTRCP/9ZJR/1zH/6vL5qeSOTmASFdQlObW+4YAAAMAAAMAAAMAAAMAAAMAAAMAAAMAAAxvEAAAAwAAAwAAAwAAE4wAAAMAAAMAAAMAAFuAAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAAADAMuAAAAABQYBATKAAAAANwGeYZakI//1bXH/Een/+rAALngAAAMAAAMAAAMAAAMAAAMAAAMAAAMAAAMAAAMAAAMAAAMAN+EAAAAFBgEBMoAAAAGuQZpileloiEf/2XyP/Fn/6mXyw21/v4X7ly3FFO60AAADAAADAAADAAADAAADAAADAAADADKWVJAQiFeS9HQZhFSJuVc/HAAAAwAAAwAAAwAAAwAAAwAAAwAAj8AAAAMAAAMABTIAAAMAAAMAAD+QAAADAAADAAQkAAADAAADAABJgAAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAAAwAXUQAAAENtZnJhAAAAK3RmcmEBAAAAAAAAAQAAAAAAAAABAAAAAAAAB9IAAAAAAAADCwEBAQAAABBtZnJvAAAAAAAAAEM=", Ke = 0.5, Je = 3e3, ee = 0.1, D = 16, te = 'video/mp4; codecs="avc1.640029"';
let W = null;
function et(n = {}) {
  return W ??= tt(n), W;
}
async function At(n = {}) {
  return (await et(n)).deinterlaces;
}
function at() {
  W = null;
}
async function tt(n) {
  const e = n.tolerance ?? Ke, i = n.timeoutMs ?? Je, t = performance.now(), s = (h) => ({
    deinterlaces: !1,
    survives: null,
    tookMs: performance.now() - t,
    error: h instanceof Error ? h.message : String(h)
  });
  if (typeof document > "u")
    return s(new Error("there is no document to decode in"));
  const r = document.createElement("video");
  r.muted = !0, r.defaultMuted = !0, r.playsInline = !0, r.preload = "auto";
  let o = null;
  try {
    o = st(r, i);
    const h = O(N(r, "loadeddata"), i), A = r.play().then(
      () => !0,
      () => !1
    );
    if (await o.ready, await h, await rt(r, i, await A), r.videoWidth === 0 || r.videoHeight === 0)
      return s(new Error("the probe clip decoded to nothing"));
    const l = nt(r);
    return {
      deinterlaces: l < 1 - e,
      survives: l,
      tookMs: performance.now() - t
    };
  } catch (h) {
    return s(h);
  } finally {
    r.pause(), r.removeAttribute("src"), r.replaceChildren(), r.load(), o && URL.revokeObjectURL(o.url);
  }
}
const G = typeof MediaSource > "u" ? globalThis.ManagedMediaSource : MediaSource, it = typeof MediaSource > "u";
function st(n, e) {
  if (!G || !G.isTypeSupported(te))
    throw new Error("the probe clip needs Media Source Extensions");
  const i = J.indexOf(","), t = atob(J.slice(i + 1)), s = new Uint8Array(t.length);
  for (let A = 0; A < t.length; A++) s[A] = t.charCodeAt(A);
  const r = new G(), o = URL.createObjectURL(r);
  if (it) {
    n.disableRemotePlayback = !0;
    const A = document.createElement("source");
    A.type = "video/mp4", A.src = o, n.append(A), n.load();
  } else
    n.src = o;
  const h = (async () => {
    await O(N(r, "sourceopen"), e);
    const A = r.addSourceBuffer(te), l = O(N(A, "updateend"), e);
    A.appendBuffer(s), await l, r.endOfStream();
  })();
  return { url: o, ready: h };
}
async function rt(n, e, i) {
  if (i) {
    const t = performance.now();
    for (; n.currentTime < ee && performance.now() - t < e; )
      await new Promise((s) => requestAnimationFrame(s));
    n.pause();
  } else
    n.currentTime = ee, await O(N(n, "seeked"), e);
}
function nt(n) {
  const e = n.videoHeight, i = document.createElement("canvas");
  i.width = D, i.height = e;
  const t = i.getContext("2d", { willReadFrequently: !0 });
  if (!t) throw new Error("there is no 2d context to read the clip with");
  t.imageSmoothingEnabled = !1, t.drawImage(n, 0, 0, D, e);
  const s = t.getImageData(0, 0, D, e).data, r = (a) => {
    let f = 0;
    for (let d = 0; d < D; d++)
      f += s[(a * D + d) * 4 + 1] ?? 0;
    return f / D;
  };
  let o = 0;
  const h = 2, A = e - 3;
  let l = r(h);
  for (let a = h + 1; a <= A; a++) {
    const f = r(a);
    o += Math.abs(f - l), l = f;
  }
  return o / (A - h) / 255;
}
function N(n, e) {
  return new Promise((i, t) => {
    n.addEventListener(e, () => i(), { once: !0 }), n.addEventListener(
      "error",
      () => {
        const s = n instanceof HTMLMediaElement ? n.error : null, r = s ? ` (MediaError ${s.code}${s.message ? `: ${s.message}` : ""})` : "";
        t(new Error(`the probe clip ${e} failed${r}`));
      },
      { once: !0 }
    );
  });
}
function O(n, e) {
  return Promise.race([
    n,
    new Promise(
      (i, t) => setTimeout(
        () => t(new Error("the probe clip took too long")),
        e
      )
    )
  ]);
}
Ue(ae);
export {
  ot as Deinterlacer,
  Me as YADIF_FRAGMENT_SHADER,
  De as YADIF_UNIFORMS,
  At as decoderDeinterlaces,
  at as forgetDecoderProbe,
  et as probeDecoder,
  ht as supportsDeinterlace
};
