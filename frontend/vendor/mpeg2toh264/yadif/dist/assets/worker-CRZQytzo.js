(function(){"use strict";const I=`#version 300 es
void main() {
  // From the vertex index alone. There is no geometry here worth a buffer.
  vec2 corner = vec2((gl_VertexID << 1) & 2, gl_VertexID & 2);
  gl_Position = vec4(corner * 2.0 - 1.0, 0.0, 1.0);
}
`;function C(n,e,t){const i=n.createProgram(),s=$(n,n.VERTEX_SHADER,t),r=$(n,n.FRAGMENT_SHADER,e);if(n.attachShader(i,s),n.attachShader(i,r),n.linkProgram(i),n.deleteShader(s),n.deleteShader(r),!n.getProgramParameter(i,n.LINK_STATUS)){const o=n.getProgramInfoLog(i);throw n.deleteProgram(i),new Error(`the deinterlacer failed to link: ${o??"no reason given"}`)}return i}function $(n,e,t){const i=n.createShader(e);if(!i)throw new Error("the deinterlacer could not create a shader");if(n.shaderSource(i,t),n.compileShader(i),!n.getShaderParameter(i,n.COMPILE_STATUS)){const s=n.getShaderInfoLog(i);throw n.deleteShader(i),new Error(`the deinterlacer failed to compile: ${s??"no reason given"}`)}return i}const se=`#version 300 es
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
`,re=`#version 300 es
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
`;function ne(n,e){const t=C(n,se,re),i=n.getAttribLocation(t,"aVertexPosition"),s=n.getAttribLocation(t,"aTextureCoord"),r=n.getUniformLocation(t,"uTexture"),o=n.getUniformLocation(t,"uMatrix"),h=n.getUniformLocation(t,"uUvMatrix"),l=n.getUniformLocation(t,"uTextColor"),u=n.getUniformLocation(t,"uBackColor");if(r==null||o==null||h==null||l==null||u==null)throw new Error("failed to initialize DEBUG_FRAGMENT_SHADER, DEBUG_VERTEX_SHADER");const a=n.createBuffer(),d=n.createBuffer();return{gl:n,...he(n,e),program:t,programUniforms:{vertex:i,textureCoord:s,texture:r,matrix:o,uvMatrix:h,textColor:l,backColor:u},positionBuffer:a,textureBuffer:d}}function he(n,e){const t=new OffscreenCanvas(0,0),i=t.getContext("2d"),s=new Map;let r=0;const o=0;let h=1;i.font=e,i.fillStyle="white";for(let u=32;u<128;u++){const a=String.fromCharCode(u),d=i.measureText(a),m=Math.ceil(d.actualBoundingBoxDescent+d.actualBoundingBoxAscent+1),f=Math.ceil(d.actualBoundingBoxLeft+d.actualBoundingBoxRight+1);s.set(a,{x:r,y:o,width:f,height:m,metrics:d}),h=Math.max(h,m),r+=f}t.width=r,t.height=h,i.font=e,i.fillStyle="white";for(const[u,a]of s)i.fillText(u,Math.floor(a.x+a.metrics.actualBoundingBoxLeft+1),Math.floor(a.metrics.actualBoundingBoxAscent+1));const l=n.createTexture();return n.bindTexture(n.TEXTURE_2D,l),n.texParameteri(n.TEXTURE_2D,n.TEXTURE_MIN_FILTER,n.LINEAR),n.texParameteri(n.TEXTURE_2D,n.TEXTURE_MAG_FILTER,n.LINEAR),n.texParameteri(n.TEXTURE_2D,n.TEXTURE_WRAP_S,n.CLAMP_TO_EDGE),n.texParameteri(n.TEXTURE_2D,n.TEXTURE_WRAP_T,n.CLAMP_TO_EDGE),n.texImage2D(n.TEXTURE_2D,0,n.RGBA,n.RGBA,n.UNSIGNED_BYTE,t),{fontTexture:l,chars:s,textureSize:{width:r,height:h}}}function oe(n){const e=n.gl;e.deleteBuffer(n.positionBuffer),e.deleteBuffer(n.textureBuffer),e.deleteTexture(n.fontTexture),e.deleteProgram(n.program)}function ae(n,e,t,i,s,r,o){const h=[],l=[],u=t;for(const m of e){if(m===`
`){t=u,i+=o;continue}const f=n.chars.get(m);if(f==null)continue;if(f.width===1){t+=f.metrics.width;continue}const p=Math.floor(t-f.metrics.actualBoundingBoxLeft),v=Math.floor(i-f.metrics.actualBoundingBoxAscent),c=p+f.width,E=v+f.height;h.push(p,v),l.push(f.x,f.y),h.push(p,E),l.push(f.x,f.y+f.height),h.push(p+f.width,E),l.push(f.x+f.width,f.y+f.height),h.push(c,E),l.push(f.x+f.width,f.y+f.height),h.push(p,v),l.push(f.x,f.y),h.push(c,v),l.push(f.x+f.width,f.y),t+=f.metrics.width}const a=n.gl;a.useProgram(n.program),a.bindBuffer(a.ARRAY_BUFFER,n.positionBuffer),a.bufferData(a.ARRAY_BUFFER,new Float32Array(h),a.STATIC_DRAW),a.vertexAttribPointer(n.programUniforms.vertex,2,a.FLOAT,!1,0,0),a.enableVertexAttribArray(n.programUniforms.vertex),a.bindBuffer(a.ARRAY_BUFFER,n.textureBuffer),a.bufferData(a.ARRAY_BUFFER,new Float32Array(l),a.STATIC_DRAW),a.vertexAttribPointer(n.programUniforms.textureCoord,2,a.FLOAT,!1,0,0),a.enableVertexAttribArray(n.programUniforms.textureCoord),a.activeTexture(a.TEXTURE0),a.bindTexture(a.TEXTURE_2D,n.fontTexture),a.uniform1i(n.programUniforms.texture,0),a.uniform3fv(n.programUniforms.textColor,[1,1,1]),a.uniform3fv(n.programUniforms.backColor,[0,0,0]);function d(m,f,p){const v=[];for(let c=0;c<f;c++)for(let E=0;E<m;E++)v.push(p[E*m+c]);return v}a.uniformMatrix4fv(n.programUniforms.matrix,!1,d(4,4,[1/(s/2),0,0,-1,0,-2/r,0,1,0,0,1,0,0,0,0,1])),a.uniformMatrix3fv(n.programUniforms.uvMatrix,!1,d(3,3,[1/n.textureSize.width,0,0,0,1/n.textureSize.height,0,0,0,1])),a.viewport(0,0,s,r),a.enable(a.BLEND),a.blendFunc(a.SRC_ALPHA,a.ONE_MINUS_SRC_ALPHA),a.drawArrays(a.TRIANGLES,0,h.length/2),a.disable(a.BLEND)}const b={firstRepeatsPrevious:0,secondRepeatsNext:1,secondRepeatsPrevious:2,previousSecondRepeated:3,firstRepeatsNext:4,previousFirstRepeated:5,phase:6},F=7,V=2,le=.004,G=1,ue=2,M=10,ce={a:"uA",b:"uB",fieldMetrics:"uFieldMetrics",first:"uFirst",size:"uSize"},H=16,W=8,fe=`#version 300 es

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
  const int BLOCK_W = ${H};
  const int BLOCK_H = ${W};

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

  float run = texelFetch(uFieldMetrics, ivec2(${b.phase}, 0), 0)[1];
  float threshold = run == 0.0 ? 0.025 : (run <= 10.0 ? 0.11 : 0.15);

  vec4 even = measure(diffEven, signedEven, float(totalEven), threshold);
  vec4 odd = measure(diffOdd, signedOdd, float(totalOdd), threshold);
  outFirst = uFirst == 0 ? even : odd;
  outSecond = uFirst == 0 ? odd : even;
}
`,de={second:"uSecond",first:"uFirst",size:"uSize"},P=8,me=`#version 300 es
precision highp float;

uniform sampler2D uSecond;
uniform sampler2D uFirst;

uniform ivec2 uSize;

layout(location = 0) out vec4 outSecond;
layout(location = 1) out vec4 outFirst;

void main()
{
  ivec2 dst = ivec2(gl_FragCoord.xy);
  ivec2 base = dst * ${P};

  vec4 second = vec4(0.0);
  vec4 first = vec4(0.0);

  for (int y = 0; y < ${P}; ++y) {
    for (int x = 0; x < ${P}; ++x) {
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
`,pe={previous:"uPrevious",second:"uSecond",first:"uFirst",size:"uSize",blocks:"uBlocks"},ve=`#version 300 es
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
  float differing = abs(signedMean) > ${le} ? blocks : sum[1];
  return vec4(sum[0], differing, sum[2] / blocks, signedMean);
}

bool same(float differing) {
  return differing <= ${V}.0;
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
  bool believed = run >= ${M}.0;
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
  if (metric == ${b.firstRepeatsPrevious}) {
    outValue = previous(${b.firstRepeatsNext});
  } else if (metric == ${b.secondRepeatsNext}) {
    outValue = fold(uSecond);
  } else if (metric == ${b.secondRepeatsPrevious}) {
    outValue = previous(${b.secondRepeatsNext});
  } else if (metric == ${b.previousSecondRepeated}) {
    outValue = previous(${b.secondRepeatsPrevious});
  } else if (metric == ${b.firstRepeatsNext}) {
    outValue = fold(uFirst);
  } else if (metric == ${b.previousFirstRepeated}) {
    outValue = previous(${b.firstRepeatsPrevious});
  } else {
    outValue = decide(
      previous(${b.phase}),
      previous(${b.firstRepeatsNext}),
      fold(uSecond),
      previous(${b.secondRepeatsNext}),
      previous(${b.secondRepeatsPrevious}),
      fold(uFirst),
      previous(${b.firstRepeatsPrevious})
    );
  }
}
`,_=16,Ee=8,be={prev:"uPrev",cur:"uCur",first:"uFirst",size:"uSize"},xe=`#version 300 es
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
  ivec2 base = block * ${_};
  float standing = 0.0;
  float woven = 0.0;
  for (int dy = 0; dy < ${_}; ++dy) {
    int y = base.y + dy;
    if (y >= uSize.y || (y & 1) == uFirst) continue;
    for (int dx = 0; dx < ${_}; ++dx) {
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
`,ge={prev:"uPrev",cur:"uCur",next:"uNext",size:"uSize",parity:"uParity",tff:"uTff",spatialCheck:"uSpatialCheck",debug:"uDebug",film:"uFilm",second:"uSecond",phase:"uPhase",fieldMetrics:"uFieldMetrics",comb:"uComb"},Te=`#version 300 es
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
  return texelFetch(uFieldMetrics, ivec2(metric, 0), 0)[1] <= ${V}.0;
}

/** The pulldown phase the detection gave this frame, or 0. See film-shader.ts. */
int detectedPhase() {
  vec4 phase = texelFetch(uFieldMetrics, ivec2(${b.phase}, 0), 0);
  // Deinterlace each field normally until the cadence is confirmed.
  return phase[1] >= ${M}.0 ? int(phase[0]) : 0;
}

bool isMixedPhase(int phase) {
  return phase == ${G} || phase == ${ue};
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
    vec4 comb = texelFetch(uComb, ivec2(x / ${_}, y / ${_}), 0);
    bool combedBlock = (mixed ? comb[1] : comb[0]) > ${Ee}.0;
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
`,w={phase:0,run:0};function O(n,e,t){return Object.fromEntries(Object.entries(t).map(([i,s])=>[i,n.getUniformLocation(e,s)]))}class q{#t;#n;#e;#o;#i;#r;#m;#f;#T;#b=null;#x=null;#a=null;#h=null;#c=0;#l=null;#s=null;#u=0;#I=0;metrics=new Float32Array(F*4);#d=0;#v=0;constructor(e){this.#t=e,this.#n=C(e,fe,I),this.#e=O(e,this.#n,ce),this.#o=C(e,me,I),this.#i=O(e,this.#o,de),this.#r=C(e,ve,I),this.#m=O(e,this.#r,pe),this.#f=C(e,xe,I),this.#T=O(e,this.#f,be)}get texture(){return this.#h?.[this.#c]?.textures[0]??null}get combTexture(){return this.#a?.textures[0]??null}resize(e,t){e===this.#d&&t===this.#v||(this.#d=e,this.#v=t,this.#S())}reset(){const e=this.#t;e.deleteSync(this.#s),this.#s=null,this.#u=0;const t=this.#h?.[this.#c];if(!t)return;const i=new Float32Array(F*4);for(let s=0;s<b.phase;s++)i[s*4+1]=1;e.bindTexture(e.TEXTURE_2D,t.textures[0]??null),e.texSubImage2D(e.TEXTURE_2D,0,0,0,F,1,e.RGBA,e.FLOAT,i)}detect(e,t,i){const s=this.#t;if(this.#d===0||this.#v===0)return;this.#k();const r=this.#b,o=this.#x,h=this.#h;if(r===null||o===null||h===null)return;const l=h[this.#c],u=h[1-this.#c];if(s.bindFramebuffer(s.FRAMEBUFFER,r.framebuffer),s.useProgram(this.#n),this.#w(0,e,this.#e.a),this.#w(1,t,this.#e.b),this.#w(2,l.textures[0],this.#e.fieldMetrics),s.uniform1i(this.#e.first,i),s.uniform2i(this.#e.size,this.#d,this.#v),s.viewport(0,0,r.width,r.height),s.drawArrays(s.TRIANGLES,0,3),s.bindFramebuffer(s.FRAMEBUFFER,o.framebuffer),s.useProgram(this.#o),this.#w(0,r.textures[0],this.#i.second),this.#w(1,r.textures[1],this.#i.first),s.uniform2i(this.#i.size,r.width,r.height),s.viewport(0,0,o.width,o.height),s.drawArrays(s.TRIANGLES,0,3),s.bindFramebuffer(s.FRAMEBUFFER,u.framebuffer),s.useProgram(this.#r),this.#w(0,l.textures[0],this.#m.previous),this.#w(1,o.textures[0],this.#m.second),this.#w(2,o.textures[1],this.#m.first),s.uniform2i(this.#m.size,o.width,o.height),s.uniform2i(this.#m.blocks,r.width,r.height),s.viewport(0,0,F,1),s.drawArrays(s.TRIANGLES,0,3),this.#c=1-this.#c,this.#u++,this.#s!==null){s.bindFramebuffer(s.FRAMEBUFFER,null);return}this.#I=this.#u,s.bindBuffer(s.PIXEL_PACK_BUFFER,this.#l),s.readPixels(0,0,F,1,s.RGBA,s.FLOAT,0),s.bindBuffer(s.PIXEL_PACK_BUFFER,null),s.bindFramebuffer(s.FRAMEBUFFER,null),this.#s=s.fenceSync(s.SYNC_GPU_COMMANDS_COMPLETE,0),s.flush()}seed(e,t){const i=this.#t,s=this.#h?.[this.#c];s&&(i.bindTexture(i.TEXTURE_2D,s.textures[0]??null),i.texSubImage2D(i.TEXTURE_2D,0,b.phase,0,1,1,i.RGBA,i.FLOAT,new Float32Array([e,t,0,0])),i.deleteSync(this.#s),this.#I=this.#u,i.bindFramebuffer(i.FRAMEBUFFER,s.framebuffer),i.bindBuffer(i.PIXEL_PACK_BUFFER,this.#l),i.readPixels(0,0,F,1,i.RGBA,i.FLOAT,0),i.bindBuffer(i.PIXEL_PACK_BUFFER,null),i.bindFramebuffer(i.FRAMEBUFFER,null),this.#s=i.fenceSync(i.SYNC_GPU_COMMANDS_COMPLETE,0),i.flush())}measureComb(e,t,i){const s=this.#t;if(this.#d===0||this.#v===0)return;this.#k();const r=this.#a;r!==null&&(s.bindFramebuffer(s.FRAMEBUFFER,r.framebuffer),s.useProgram(this.#f),this.#w(0,e,this.#T.prev),this.#w(1,t,this.#T.cur),s.uniform1i(this.#T.first,i),s.uniform2i(this.#T.size,this.#d,this.#v),s.viewport(0,0,r.width,r.height),s.drawArrays(s.TRIANGLES,0,3),s.bindFramebuffer(s.FRAMEBUFFER,null))}poll(){const e=this.#t,t=this.#s;if(t===null||this.#l===null)return null;switch(e.clientWaitSync(t,0,0)){case e.ALREADY_SIGNALED:case e.CONDITION_SATISFIED:return e.bindBuffer(e.PIXEL_PACK_BUFFER,this.#l),e.getBufferSubData(e.PIXEL_PACK_BUFFER,0,this.metrics),e.bindBuffer(e.PIXEL_PACK_BUFFER,null),e.deleteSync(t),this.#s=null,{phase:this.metrics[b.phase*4]??0,run:this.metrics[b.phase*4+1]??0,age:this.#u-this.#I};default:return null}}destroy(){const e=this.#t;if(this.#S(),this.#h!==null){for(const t of this.#h)U(e,t);this.#h=null}e.deleteSync(this.#s),this.#s=null,e.deleteBuffer(this.#l),this.#l=null,e.deleteProgram(this.#n),e.deleteProgram(this.#o),e.deleteProgram(this.#r),e.deleteProgram(this.#f)}#w(e,t,i){const s=this.#t;s.activeTexture(s.TEXTURE0+e),s.bindTexture(s.TEXTURE_2D,t??null),s.uniform1i(i,e)}#S(){const e=this.#t;this.#b!==null&&U(e,this.#b),this.#x!==null&&U(e,this.#x),this.#a!==null&&U(e,this.#a),this.#b=null,this.#x=null,this.#a=null}#k(){const e=this.#t;if(this.#b===null||this.#x===null||this.#a===null){this.#S();const t=Math.ceil(this.#d/H),i=Math.ceil(this.#v/(W*2));this.#b=L(e,t,i,2),this.#x=L(e,Math.ceil(t/P),Math.ceil(i/P),2),this.#a=L(e,Math.ceil(this.#d/_),Math.ceil(this.#v/_),1)}this.#h===null&&(this.#h=[L(e,F,1,1),L(e,F,1,1)],this.#c=0,this.reset()),this.#l===null&&(this.#l=e.createBuffer(),e.bindBuffer(e.PIXEL_PACK_BUFFER,this.#l),e.bufferData(e.PIXEL_PACK_BUFFER,this.metrics.byteLength,e.STREAM_COPY),e.bindBuffer(e.PIXEL_PACK_BUFFER,null))}}function L(n,e,t,i){const s=n.createFramebuffer();n.bindFramebuffer(n.FRAMEBUFFER,s);const r=[];for(let l=0;l<i;l++){const u=n.createTexture();n.bindTexture(n.TEXTURE_2D,u),n.texParameteri(n.TEXTURE_2D,n.TEXTURE_MIN_FILTER,n.NEAREST),n.texParameteri(n.TEXTURE_2D,n.TEXTURE_MAG_FILTER,n.NEAREST),n.texImage2D(n.TEXTURE_2D,0,n.RGBA32F,e,t,0,n.RGBA,n.FLOAT,null),n.framebufferTexture2D(n.FRAMEBUFFER,n.COLOR_ATTACHMENT0+l,n.TEXTURE_2D,u,0),r.push(u)}n.drawBuffers(r.map((l,u)=>n.COLOR_ATTACHMENT0+u));const o=n.checkFramebufferStatus(n.FRAMEBUFFER)===n.FRAMEBUFFER_COMPLETE;n.bindFramebuffer(n.FRAMEBUFFER,null);const h={framebuffer:s,textures:r,width:e,height:t};if(!o)throw U(n,h),new Error("failed to allocate framebuffer");return h}function U(n,{framebuffer:e,textures:t}){n.deleteFramebuffer(e);for(const i of t)n.deleteTexture(i)}function A(n,e=0,t=n.length){const i=new DataView(n.buffer,n.byteOffset,n.byteLength),s=[];for(let r=e;r<t;){if(r+8>t)throw new Error("Incomplete MP4 box");const o=i.getUint32(r);if(o<8||r+o>t)throw new Error("Invalid MP4 box size");s.push({type:String.fromCharCode(...n.subarray(r+4,r+8)),start:r,body:r+8,end:r+o}),r+=o}return s}function ye(n,e){for(const t of A(n,e.body,e.end).filter(i=>i.type==="trak")){let i=t;for(const s of["mdia","minf","stbl","stsd"]){const r=A(n,i.body,i.end).find(o=>o.type===s);if(!r)break;i=r}if(i.type==="stsd")for(const s of A(n,i.body+8,i.end)){if(s.type!=="avc1")continue;const r=A(n,s.body+78,s.end).find(l=>l.type==="avcC");if(!r)throw new Error("AVC sample entry has no avcC");const o=n.slice(r.body,r.end);return{codec:"avc1."+Array.from(o.subarray(1,4)).map(l=>l.toString(16).padStart(2,"0")).join(""),description:o}}}return null}class Fe{#t;#n=null;#e=null;#o=[];#i=0;#r=null;#m=[];#f=new Set;#T=!1;#b=!1;#x=!1;#a=!1;#h=!1;#c=new WeakMap;constructor(e){this.#t=e,e.addEventListener("seeking",this.#s),e.addEventListener("ratechange",this.#s)}get active(){return this.#a}append(e){if(this.#x)return;const t=new Uint8Array(e),i=new DataView(e);try{for(const r of A(t)){if(r.type==="moov"){this.#n=ye(t,r);const o=this.#n;o&&VideoDecoder.isConfigSupported(o).then(h=>{this.#c.set(o,h.supported===!0)}).catch(h=>this.#u(h))}if(!(r.type!=="moof"||this.#n===null))for(const o of A(t,r.body,r.end).filter(h=>h.type==="traf")){const h=A(t,o.body,o.end),l=h.find(p=>p.type==="tfhd");if(!l||i.getUint32(l.body+4)!==1)continue;const u=h.find(p=>p.type==="tfdt"),a=h.find(p=>p.type==="trun");if(!u||!a||i.getUint32(u.body)!==16777216||i.getUint32(a.body)!==16781057)throw new Error("Unexpected mpeg2toh264 video fragment layout");let d=Number(i.getBigUint64(u.body+4)),m=r.start+i.getInt32(a.body+8);const f=i.getUint32(a.body+4);if(a.body+12+f*16>a.end)throw new Error("Incomplete video samples");for(let p=0;p<f;p++){const v=a.body+12+p*16,c=i.getUint32(v),E=i.getUint32(v+4),g=i.getUint32(v+8),k=i.getInt32(v+12);if(m<0||m+E>t.length)throw new Error("Video sample outside fragment");this.#o.push({config:this.#n,decodeTime:d/9e4,timestamp:Math.round((d+k)*1e6/9e4),duration:Math.round(c*1e6/9e4),type:g&65536?"delta":"key",data:t.subarray(m,m+E)}),d+=c,m+=E}}}const s=this.#t.buffered;if(s.length>0){let r=0;for(let o=0;o<(this.#a?this.#i:this.#o.length);o++){const h=this.#o[o];h.type==="key"&&h.timestamp/1e6<=s.start(0)&&(r=o)}r>0&&(this.#o.splice(0,r),this.#i=Math.max(0,this.#i-r))}}catch(s){this.#u(s)}}take(){if(this.#x||this.#t.playbackRate<=1.25||this.#n===null||this.#c.get(this.#n)!==!0){this.#a&&this.#s();return}this.#a||(this.#s(),this.#a=!0);const e=this.#t.currentTime;try{for(;this.#i<this.#o.length&&(this.#r?.decodeQueueSize??0)<6&&this.#m.length<12;){const i=this.#o[this.#i];if(i.decodeTime>e+.25)break;if(this.#e!==i.config){if(this.#r){if(!this.#b){this.#b=!0;const r=this.#r;r.flush().then(()=>{this.#r===r&&(r.close(),this.#r=null,this.#e=null,this.#b=!1)}).catch(o=>{this.#r===r&&this.#u(o)})}break}const s=new VideoDecoder({output:r=>{this.#r!==s?r.close():this.#l(r)},error:r=>{this.#r===s&&this.#u(r)}});this.#r=s,this.#r.configure(i.config),this.#e=i.config}(i.duration??0)<1e3&&this.#f.add(i.timestamp),this.#r.decode(new EncodedVideoChunk(i)),this.#i++}if(this.#T&&this.#i===this.#o.length&&this.#r&&!this.#b){this.#b=!0;const i=this.#r;i.flush().catch(s=>{this.#r===i&&this.#u(s)})}}catch(i){this.#u(i);return}const t=this.#m[0];return!t||t.timestamp/1e6>e+.003*this.#t.playbackRate?this.#h?null:void 0:(this.#h=!0,this.#m.shift())}#l=e=>{this.#f.delete(e.timestamp)||e.timestamp/1e6<this.#t.currentTime-(this.#h?.1:.04)?e.close():this.#m.push(e)};#s=()=>{this.#r&&this.#r.state!=="closed"&&this.#r.close(),this.#r=null,this.#e=null;for(const e of this.#m)e.close();this.#m=[],this.#f.clear(),this.#b=!1,this.#a=!1,this.#h=!1,this.#i=0;for(let e=0;e<this.#o.length;e++){const t=this.#o[e];t.type==="key"&&t.timestamp/1e6<=this.#t.currentTime&&(this.#i=e)}};finish(){this.#T=!0}suspend(){this.#s()}reset(){this.#s(),this.#o=[],this.#i=0,this.#n=null,this.#T=!1,this.#x=!1}destroy(){this.reset(),this.#t.removeEventListener("seeking",this.#s),this.#t.removeEventListener("ratechange",this.#s)}#u(e){this.#s(),this.#x=!0,console.warn("mpeg2toh264: decoded video input unavailable",e)}}const K=["mozParsedFrames","mozDecodedFrames","mozPresentedFrames","mozPaintedFrames"];function Re(n){return K.every(e=>e in n)}function _e(n){return n.ownerDocument?.defaultView?.performance.timeOrigin??performance.timeOrigin}const we=250,Ae=500;class Se{#t;#n;#e;#o=null;#i=null;#r=null;#m=null;#f=!0;#T=null;#b=null;#x=0;#a;#h;#c=null;#l=null;#s=null;#u=null;#I=0;#d=[];#v=[];constructor(e,t){if(this.#t=e,this.#n=t,this.#e=Re(e)?e:null,this.#a=this.#e===null&&typeof VideoFrame<"u",this.#h=this.#a&&e.playbackRate>1,this.#e){for(const i of["emptied","seeking","seeked"])e.addEventListener(i,this.#O);for(const i of["pause","playing","waiting","ratechange"])e.addEventListener(i,this.#V)}if(this.#a)for(const i of["loadeddata","playing","pause","ended","seeking","seeked","emptied","ratechange"])e.addEventListener(i,this.#S)}get captureDriven(){return this.#h}request(e){if(this.#i===null){if(this.#i=e,this.#h){this.#k();return}this.#o=this.#e?requestAnimationFrame(this.#Q):this.#t.requestVideoFrameCallback(this.#N)}}cancel(){this.#o!==null&&(this.#e?cancelAnimationFrame(this.#o):this.#t.cancelVideoFrameCallback(this.#o)),this.#o=null,this.#i=null,this.#c?.(),this.#c=null,this.#s!==null&&this.#t.cancelVideoFrameCallback(this.#s),this.#s=null,this.#w(),this.#u=null,this.#d=[],this.#h=this.#a&&this.#t.playbackRate>1,this.#O()}destroy(){this.cancel();for(const e of["emptied","seeking","seeked"])this.#t.removeEventListener(e,this.#O);for(const e of["pause","playing","waiting","ratechange"])this.#t.removeEventListener(e,this.#V);for(const e of["loadeddata","playing","pause","ended","seeking","seeked","emptied","ratechange"])this.#t.removeEventListener(e,this.#S)}flush(e){if(this.#h)for(this.#t.ownerDocument!==this.#l&&(this.#c?.(),this.#c=null,this.#k());this.#v.length>0&&this.#i!==null;){const t=this.#v.shift(),i=t.frame;try{this.#oe(e,{width:i.visibleRect?.width??i.codedWidth,height:i.visibleRect?.height??i.codedHeight,mediaTime:i.timestamp/1e6,presentedFrames:t.count,expectedDisplayTime:Math.max(t.at,e),timeOrigin:performance.timeOrigin,frame:i})}finally{i.close()}}}#w(){for(const e of this.#v)e.frame.close();this.#v=[]}#S=e=>{const t=this.#a&&this.#t.playbackRate>1;if(t!==this.#h){const i=this.#i;this.cancel(),this.#h=t,i!==null&&this.request(i);return}["seeking","seeked","emptied","ratechange"].includes(e.type)&&(this.#u=null,this.#d=[]),this.#h&&((e.type==="pause"||e.type==="ended")&&this.flush(performance.now()),this.#w(),this.#c?.(),this.#c=null,this.#i!==null&&this.#k())};#k(){if(!this.#h||this.#c!==null||this.#i===null||(this.#t.paused||this.#t.ended)&&this.#u!==null)return;this.#s===null&&typeof this.#t.requestVideoFrameCallback=="function"&&(this.#s=this.#t.requestVideoFrameCallback(this.#He));const e=Math.max(4,8/Math.max(1,this.#t.playbackRate)),t=this.#t.ownerDocument?.defaultView;if(this.#l=this.#t.ownerDocument,t){const i=t.setTimeout(this.#he,e);this.#c=()=>t.clearTimeout(i)}else{const i=setTimeout(this.#he,e);this.#c=()=>clearTimeout(i)}}#He=()=>{this.#s=null,this.#c?.(),this.#c=null,this.#he()};#he=()=>{this.#c=null;const e=this.#t;if(this.#i===null)return;if(e.readyState<2||e.seeking){this.#k();return}let t,i=!1;try{const s=this.#n?.();if(s===null){this.#k();return}i=s!==void 0,t=s??new VideoFrame(e)}catch(s){if(!(s instanceof DOMException)||s.name!=="InvalidStateError")throw s;this.#k();return}if(t.timestamp===this.#u)t.close();else{let s=1;if(this.#u!==null){const o=t.timestamp-this.#u;if(o>1e3&&o<25e4&&(this.#d.push(o),this.#d.length>7&&this.#d.shift()),o>0&&this.#d.length>0){const h=[...this.#d].sort((u,a)=>u-a),l=h[Math.floor(h.length/2)];s=Math.max(1,Math.round(o/l))}}this.#u=t.timestamp,this.#I+=s;const r=performance.now()+(i?(t.timestamp/1e6-e.currentTime)*1e3/e.playbackRate:0);for(this.#v.push({frame:t,at:r,count:this.#I});this.#v.length>4;)this.#v.shift().frame.close()}this.#k()};#V=()=>{this.#T=null,this.#b=null,this.#x=0};#O=()=>{this.#r=null,this.#m=null,this.#f=!0,this.#V()};#N=(e,t)=>{this.#oe(e,{width:t.width,height:t.height,mediaTime:t.mediaTime,presentedFrames:t.presentedFrames,expectedDisplayTime:t.expectedDisplayTime,timeOrigin:_e(this.#t)})};#oe=(e,t)=>{const i=this.#i;this.#o=null,this.#i=null,i?.(e,t)};#Q=e=>{const t=this.#e,i=K.map(h=>t[h]);this.#r?.some((h,l)=>i[l]<h)&&this.#O(),this.#r=i;const s=t.mozPaintedFrames,r=!t.seeking&&t.readyState>=2&&t.videoWidth>0&&t.videoHeight>0,o=this.#m===null&&(s>0||t.paused&&(t.mozPresentedFrames>0||t.mozDecodedFrames>0));if(r&&(o||this.#m!==null&&s!==this.#m)){if(this.#T!==null&&e-this.#T>Ae&&(this.#V(),this.#f=!0),!t.paused&&!t.ended){const l=this.#b;if(l&&e-l.at>=we){const u=s-l.frames;if(u>0){const a=(e-l.at)/u;a>=4&&a<=200&&(this.#x=this.#x?this.#x+(a-this.#x)*.25:a)}this.#b=null}this.#b??={at:e,frames:s}}this.#T=e,this.#m=s;const h=this.#f;this.#f=!1,this.#oe(e,{width:t.videoWidth,height:t.videoHeight,mediaTime:t.currentTime,presentedFrames:s,expectedDisplayTime:e,timeOrigin:performance.timeOrigin,mozTiming:{periodMs:this.#x,discontinuity:h}})}else this.#o=requestAnimationFrame(this.#Q)}}let ke=null;const De=.5,y=4,X=5,S=X+1,Q=1e3,j=4,N=200,Ce=.25,Me=1e3/60,Pe=`#version 300 es
void main() {
  // One triangle over the whole viewport, from the vertex index alone. There
  // is no geometry here worth a buffer: every pixel is the fragment shader's.
  vec2 corner = vec2((gl_VertexID << 1) & 2, gl_VertexID & 2);
  gl_Position = vec4(corner * 2.0 - 1.0, 0.0, 1.0);
}
`,Le=.75,Ue=.1,Y=1,Be=.02,Ie=.1,J=1,Oe=4,z=5,Ne=4,Z=1001/3e4,B=3,ze=60,Ge=3,Xe={2:0,3:.25,4:.5,5:.75},$e=`#version 300 es
precision highp float;
uniform sampler2D uField;
uniform bool uFlip;
out vec4 fragColor;
void main() {
  ivec2 position = ivec2(gl_FragCoord.xy);
  if (uFlip) position.y = textureSize(uField, 0).y - 1 - position.y;
  fragColor = texelFetch(uField, position, 0);
}
`,Ve={requestAnimationFrame:n=>requestAnimationFrame(n),cancelAnimationFrame:n=>cancelAnimationFrame(n)};class He extends EventTarget{encodedVideo;#t;#n;#e;#o;#i;#r=null;#m;#f;#T;#b;#x;#a=[];#h=[];#c=S-1;#l=null;#s=[];#u=null;#I=0;#d=null;#v=null;#w;#S=Me;#k=0;#He=0;#he=0;#V=0;#O=null;#N=null;#oe=null;#Q=null;#j=null;#Me=null;#de=null;#Y=null;#M(){this.#s.length=0,this.#O=null,this.#oe=null,this.#V=0}#me=null;#lt;#We;#J;#pe;#ae=0;#H;#L;#R=0;#A=0;#C=0;#U=y-1;#y=0;#Z=0;#qe=0;#Pe=!1;#F=!1;#le=0;#Ke=!1;#z=!1;#g=null;#ve=[];#B=!1;#ut;#ct;#_;#Ee;#ee;#ft;#p=null;#E;#Le=!1;#dt=0;#mt=!1;#fi=0;#Ue=!1;#Qe=!1;#be=null;#di=0;#Be=new Map;#P={filtered:0,missed:0,degraded:0,discontinuities:0,resynced:0,late:0,queueResetted:0};#Ie=0;#je=0;#Ye=0;#te=0;#xe=0;#ue=0;#ge=0;#Te=0;#ye;#Je=[];#Fe=[];#Oe=0;#Re=0;#Ne=0;#_e=0;#we=w;#ce=0;#D=w;#W=!1;#G=null;#X=0;#Ae=!1;#Se=null;#Bt="";#Ze=[0,0,0,0,0,0];#pt=0;#fe=null;#vt=null;#Et=0;constructor(e,t={},i=null){super(),this.#e=e,this.#J=t.doubleRate??!1,this.#pe=t.spatialCheck??!0,this.#H=t.debug??!1,this.#L=t.film??!1,this.#N=t.interpolator??null,this.#j=t.scaler??null,this.#ut=t.onStats,this.#ct=t.onFailure,this.#_=i,this.#ee=i?"main":t.rendering??"main",this.#ft=t.workerUrl??ke,this.#E=this.#ee==="main"?"main":"idle",this.#n=i?i.canvas:document.createElement("canvas"),this.#t=i?.canvas??(this.#ee==="main"?this.#n:document.createElement("canvas")),this.#Ee=e,i||(this.#n.style.cssText="position:absolute;pointer-events:none;visibility:hidden");const s=this.#t.getContext("webgl2",{alpha:!0,antialias:!1,depth:!1,stencil:!1,preserveDrawingBuffer:!1,powerPreference:"high-performance"});if(!(s instanceof WebGL2RenderingContext))throw new Error("this browser has no WebGL2");this.#i=s,this.#L&&(this.#Nt(),this.#r=new q(s)),this.#m=ee(s,Te);const r=this.#m;this.#f=Object.fromEntries(Object.entries(ge).map(([o,h])=>[o,s.getUniformLocation(r,h)])),this.#T=ee(s,$e),this.#b=s.getUniformLocation(this.#T,"uField"),this.#x=s.getUniformLocation(this.#T,"uFlip"),this.#ye=s.getExtension("EXT_disjoint_timer_query_webgl2"),this.#t.addEventListener("webglcontextlost",this.#ci),this.#lt=i?null:new ResizeObserver(()=>this.#$e()),this.#We=i?null:new ResizeObserver(([o])=>{if(!o)return;const h=this.#n.ownerDocument?.defaultView?.devicePixelRatio||1,l={width:Math.round(o.contentRect.width*h),height:Math.round(o.contentRect.height*h)},u=o.devicePixelContentBoxSize?.[0];this.#de=u&&Math.abs(u.inlineSize-l.width)<=1&&Math.abs(u.blockSize-l.height)<=1?{width:u.inlineSize,height:u.blockSize}:l,this.#Pt()}),this.#w=i?null:new MutationObserver(()=>{this.#n.ownerDocument!==this.#v&&this.#$e()}),this.encodedVideo=!i&&typeof VideoDecoder<"u"?new Fe(e):null,this.#o=new Se(e,()=>this.encodedVideo?.take()),e.addEventListener("emptied",this.#ai),e.addEventListener("resize",this.#ni),e.addEventListener("pause",this.#ne),e.addEventListener("ended",this.#ne),e.addEventListener("seeking",this.#ui),e.addEventListener("seeked",this.#ne),e.addEventListener("ratechange",this.#ne)}get running(){return this.#F&&(this.#g?.interlaced??!0)}get canvas(){return this.#n}get#It(){return this.#g?.topFieldFirst!==!1}#Ot(){return{doubleRate:this.#J,spatialCheck:this.#pe,film:this.#L,debug:this.#H}}get enabled(){return this.#Ke}set enabled(e){this.#Ke=e,this.#gt(),this.#p?.postMessage({type:"enabled",enabled:e})}set scan(e){const t=this.#g?.interlaced!==e?.interlaced,i=t||this.#g?.topFieldFirst!==e?.topFieldFirst;this.#g=e,!(i&&(!this.#De()||this.#g!==e))&&(this.#p?.postMessage({type:"scan",scan:e}),i&&(this.#y=0,this.#M(),this.#q(),this.#$(),t&&(this.#R=0),this.#l=null,this.#K(!1)),this.#gt(),i&&((e?.interlaced??!0)&&(this.#_||this.#E==="main")?this.#Xe():this.#wt()))}get scan(){return this.#g}set videoTimeline(e){this.#ve=e,this.#p?.postMessage({type:"timeline",videoTimeline:e}),e.length===0&&(this.#g=null),this.#gt()}get videoTimeline(){return this.#ve}get container(){return this.#me??this.#e}get doubleRate(){return this.#J}set doubleRate(e){e!==this.#J&&(this.#J=e,this.#ke(),this.#M(),this.#xt())}get spatialCheck(){return this.#pe}set spatialCheck(e){e!==this.#pe&&(this.#pe=e,this.#ke())}get film(){return this.#L}set film(e){const t=this.#p?this.#vt:this.#fe;if(!(e===this.#L&&(e===!1||t===null))){if(this.#p){this.#L=e,this.#ke(e?"film":void 0);return}if(e){if(!this.#De())return;try{this.#zt()}catch(i){this.#L=!0,this.#ke(),this.#et(`film detector unavailable: ${i instanceof Error?i.message:String(i)}`);return}}if(this.#L=e,this.#ke(),!e){if(!this.#De())return;this.#W=!1,this.#D=w,this.#q(),this.#$(),this.#r?.destroy(),this.#r=null}this.#xt()}}get debug(){return this.#H}set debug(e){e!==this.#H&&(this.#H=e,this.#ke())}get interpolator(){return this.#N}set interpolator(e){e!==this.#N&&(this.#N=e,this.#Q=null,this.#M(),this.#xt())}get scaler(){return this.#j}set scaler(e){this.#j=e,this.#Pt()}get#bt(){return this.#J||this.#L||(this.#N?.wants("frame")??!1)}#xt(){this.#z||(this.#bt?(this.#A>0&&this.#ri(),(this.#g?.interlaced??!0)&&(this.#_||this.#E==="main")&&this.#Xe()):(this.#l=null,this.#K(!1),this.#Ve()))}#ke(e){this.#p?.postMessage({type:"settings",options:this.#Ot(),retryFilm:e})}#Nt(){if(this.#i.getExtension("EXT_color_buffer_float")===null)throw new Error("film needs EXT_color_buffer_float")}#zt(){this.#Nt(),this.#r??=new q(this.#i),this.#A>0&&this.#r.resize(this.#A,this.#C)}#gt(){this.#Ke&&(this.#ve.length>0||(this.#g?.interlaced??!0))?this.start():this.stop()}#mi(){return this.#_||this.#ee==="main"?!1:this.#E==="starting"||this.#E==="active"?!0:typeof Worker<"u"&&typeof VideoFrame<"u"&&typeof OffscreenCanvas<"u"&&this.#ft!==null&&"transferControlToOffscreen"in HTMLCanvasElement.prototype?(this.#Gt(),!0):this.#ee==="auto"?(this.#tt(),!1):(this.#E="failed",this.#F=!1,!0)}#Gt(){this.#ie(),this.#p?.terminate(),this.#p=null,this.#Ue=!1,this.#Qe=!1,this.#vt=null,this.#Et=0;let e=this.#n;if(this.#mt){e=document.createElement("canvas"),e.className=this.#n.className;const r=this.#n.getAttribute("style");r===null?e.removeAttribute("style"):e.setAttribute("style",r),e.style.visibility="hidden",this.#n.parentElement&&this.#n.replaceWith(e),this.#n=e}const t=++this.#dt;this.#E="starting";let i,s;try{s=e.transferControlToOffscreen(),this.#mt=!0,i=new Worker(this.#ft,{type:"module"})}catch(r){this.#ze(r instanceof Error?r.message:String(r));return}this.#p=i,i.onmessage=r=>{t===this.#dt&&this.#pi(r.data)},i.onerror=r=>{t===this.#dt&&(r.preventDefault(),this.#ze(r.message||"the deinterlacer worker failed"))},i.postMessage({type:"initialize",canvas:s,options:this.#Ot(),scan:this.#g,videoTimeline:this.#ve,enabled:this.#F,video:this.#yt()},[s])}#pi(e){switch(e.type){case"ready":this.#E="active",this.#F&&(this.#Ge(),this.#ot());break;case"failed":this.#ze(e.message);break;case"consumed":{this.#Ue=!1,this.#Qe=!0;const t=this.#be;this.#be=null,t&&this.#$t(t);break}case"visibility":this.#n.style.visibility=e.visible?"visible":"hidden";break;case"stats":{const t={...e.stats,dropped:this.#e.getVideoPlaybackQuality?.().droppedVideoFrames??0},i=t.filmError??null,s=this.#Et;if(this.#vt=i,this.#Et=e.filmFailure,i!==null&&e.filmFailure!==s){this.dispatchEvent(new CustomEvent("failure",{detail:i}));try{this.#ct?.(i)}catch{}}this.dispatchEvent(new CustomEvent("stats",{detail:t})),this.#ut?.(t);break}case"capture":{const t=this.#Be.get(e.id);if(this.#Be.delete(e.id),!t){e.image?.close();break}e.image?t.resolve(e.image):createImageBitmap(this.#e).then(t.resolve,t.reject);break}}}#Tt(e){if(this.dispatchEvent(new CustomEvent("failure",{detail:e})),!this.#_)try{this.#ct?.(e)}catch{}}#et(e){this.#fe!==e&&(this.#fe=e,this.#W=!1,this.#D=w,this.#q(),this.#$(),this.#r?.destroy(),this.#r=null,this.#Tt(e))}#De(){return this.#z?!1:(this.#p||(this.#fe=null),!0)}#ze(e){if(this.#E==="starting"&&this.#ee==="auto"&&!this.#Le){this.#tt();return}if(this.#Xt(e),!this.#Le){this.#Le=!0,this.#Gt();return}console.error(`Deinterlacer Worker stopped: ${e}`),this.#E="failed",this.#p?.terminate(),this.#p=null,this.#ie(),this.#Tt(`deinterlacer worker stopped: ${e}`),this.stop()}#tt(){const e=this.#t;e.className=this.#n.className;const t=this.#n.getAttribute("style");t===null?e.removeAttribute("style"):e.setAttribute("style",t),e.style.visibility="hidden",this.#n.parentElement&&this.#n.replaceWith(e),this.#n=e,this.#mt=!1,this.#p?.terminate(),this.#p=null,this.#E="main",this.#ie(),this.#F&&(this.#Ge(),this.#ot(),(this.#g?.interlaced??!0)&&this.#Xe())}#ie(){this.#be?.frame.close(),this.#be=null}#Xt(e){for(const t of this.#Be.values())t.reject(new Error(e));this.#Be.clear()}start(){if(!(this.#F||this.#z||this.#B)&&(this.#le++,this.#F=!0,this.#li(),!!this.#De())){if(this.#Ci(),this.#ot(),this.#mi()){this.#p?.postMessage({type:"enabled",enabled:!0}),this.#E==="active"&&this.#Ge();return}this.#Ge(),(this.#g?.interlaced??!0)&&this.#Xe()}}stop(){this.#le++,this.#F&&(this.#F=!1,this.#o.cancel(),this.encodedVideo?.suspend(),this.#jt(),this.#wt(),this.#y=0,this.#l=null,this.#K(!1),this.#ie(),this.#p?.postMessage({type:"enabled",enabled:!1}))}destroy(){if(!this.#z){this.#z=!0,this.#Ke=!1,this.stop(),this.#p?.postMessage({type:"destroy"}),this.#p?.terminate(),this.#p=null,this.#ie(),this.#Xt("the deinterlacer was destroyed"),this.#v?.removeEventListener("visibilitychange",this.#kt),this.#v=null,this.#w?.disconnect(),this.#t.removeEventListener("webglcontextlost",this.#ci),this.#o.destroy(),this.encodedVideo?.destroy(),this.#e.removeEventListener("emptied",this.#ai),this.#e.removeEventListener("resize",this.#ni),this.#e.removeEventListener("pause",this.#ne),this.#e.removeEventListener("ended",this.#ne),this.#e.removeEventListener("seeking",this.#ui),this.#e.removeEventListener("seeked",this.#ne),this.#e.removeEventListener("ratechange",this.#ne),this.#Mi();for(const e of this.#a)this.#i.deleteTexture(e);this.#a=[],this.#Ve(),this.#Lt();for(const e of[...this.#Je,...this.#Fe.map(({q:t})=>t)])this.#i.deleteQuery(e);this.#Je.length=0,this.#Fe.length=0,this.#r?.destroy(),this.#r=null,this.#Se!==null&&(oe(this.#Se),this.#Se=null),this.#i.deleteProgram(this.#m),this.#i.deleteProgram(this.#T),this.#i.getExtension("WEBGL_lose_context")?.loseContext()}}capture(){if(this.#E==="active"&&this.#n.style.visibility==="visible"&&this.#p){const s=++this.#di,r=new Promise((o,h)=>{this.#Be.set(s,{resolve:o,reject:h})});return this.#p.postMessage({type:"capture",id:s,width:this.#e.videoWidth,height:this.#e.videoHeight}),r}if(this.#E==="starting"||this.#E==="failed")return createImageBitmap(this.#e);const e=this.#l;if(this.#_&&(!this.#F||this.#B||!e))return Promise.reject(new Error("no rendered picture is available"));if(!this.#F||this.#B||!e)return createImageBitmap(this.#e);e.kind==="texture"?this.#at(e.texture,e.flip,!1):this.#re(e.flush,e.second,null,!1);const t=this.#e.videoWidth,i=this.#e.videoHeight;return t>0&&i>0&&(t!==this.#t.width||i!==this.#t.height)?createImageBitmap(this.#t,{resizeWidth:t,resizeHeight:i,resizeQuality:"high"}):createImageBitmap(this.#t)}addEventListener(e,t,i){super.addEventListener(e,t,i)}removeEventListener(e,t,i){super.removeEventListener(e,t,i)}#Ge(){this.#_||!this.#F||this.#o.request(this.#yi)}#yt(){const e=[];for(let t=0;t<this.#e.buffered.length;t++)e.push({start:this.#e.buffered.start(t),end:this.#e.buffered.end(t)});return{currentTime:this.#e.currentTime,playbackRate:this.#e.playbackRate,seeking:this.#e.seeking,paused:this.#e.paused,ended:this.#e.ended,readyState:this.#e.readyState,videoWidth:this.#e.videoWidth,videoHeight:this.#e.videoHeight,buffered:e}}#vi(e,t,i){let s;try{s=i?.clone()??new VideoFrame(this.#e,{timestamp:Math.max(0,Math.round(t.mediaTime*1e6))})}catch(o){const h=o instanceof Error?o.message:String(o);this.#ee==="auto"&&!this.#Qe&&!this.#Le?(this.#tt(),this.#st(e,t)):this.#ze(h);return}const r={id:++this.#fi,frame:s,now:e,metadata:t,video:this.#yt()};if(this.#Ue){this.#be?.frame.close(),this.#be=r;return}this.#$t(r)}#$t(e){const t=this.#p;if(!t||this.#E!=="active"){e.frame.close();return}this.#Ue=!0;const i={type:"frame",id:e.id,frame:e.frame,metadata:e.metadata,video:e.video};try{t.postMessage(i,[e.frame])}catch(s){this.#Ue=!1,e.frame.close();const r=s instanceof Error?s.message:String(s);this.#ee==="auto"&&!this.#Qe&&!this.#Le?(this.#tt(),this.#st(e.now,e.metadata)):this.#ze(r)}}#Ei(e,t,i){this.#Se==null&&(this.#Se=ne(this.#i,"20px monospace")),ae(this.#Se,e,t,i,this.#A,this.#C,20)}#Vt(e){if(this.#ye==null||this.#Fe.length>30)return;const t=this.#Je.pop()??this.#i.createQuery();return this.#i.beginQuery(this.#ye.TIME_ELAPSED_EXT,t),this.#Fe.push({q:t,isField:e}),t}#it(e){this.#ye!=null&&(e!=null&&this.#i.endQuery(this.#ye.TIME_ELAPSED_EXT),this.#Fe=this.#Fe.filter(({q:t,isField:i})=>{if(this.#i.getQueryParameter(t,this.#i.QUERY_RESULT_AVAILABLE)){const s=this.#i.getQueryParameter(t,this.#i.QUERY_RESULT);return i?(this.#Ne+=s,this.#_e++):(this.#Oe+=s,this.#Re++),this.#Je.push(t),!1}return!0}))}#q(){this.#G=null,this.#X=0,this.#Ae=!1}#Ht(e){if(this.#X===0||this.#G===null)return;const t=e-this.#G.mediaTime;if(t<0||t>ze){this.#q();return}const i=this.#X===B&&!this.#Ae?Ge:(this.#G.phase-1+Math.round(t/Z))%z+1;this.#we=this.#D={phase:i,run:M},this.#ce=0,this.#r?.seed(i,M),this.#X--,this.#X===0&&(this.#Ae=!1)}#Wt(e,t){const i=e.mediaTime-this.#Z;return t||e.mozTiming?.discontinuity===!0||i<0||i>De}#$(){this.#D=w,this.#we=w,this.#ce=0,this.#W=!1,this.#r?.reset()}#bi(){const{prev:e,cur:t,next:i}=this.#ii(!1),s=this.#a[e],r=this.#a[t],o=this.#a[i];if(!s||!r||!o)return;const h=this.#g?.topFieldFirst!==!1?0:1;this.#r?.detect(r,o,h),this.#r?.measureComb(s,r,h)}#xi(){const e=this.#r?.poll()??null;e!==null&&(this.#we=e,this.#ce=e.age),this.#ce++;const{phase:t,run:i}=this.#we;t===0||this.#ce>Math.ceil(z*Math.max(1,this.#e.playbackRate))?this.#D=w:this.#D={phase:(t-1+this.#ce)%z+1,run:i}}#gi(e){const t=[],i=this.#r?.metrics??new Float32Array(0);for(let r=0;r<b.phase;r++){const o=i[r*4]??0,h=i[r*4+1]??0,l=i[r*4+2]??0,u=i[r*4+3]??0;t.push(`${o.toFixed(3)},${h.toString().padStart(4)},${l.toFixed(3)},${u.toFixed(4)}`)}const s=this.#Ze.map((r,o)=>`${o===0?"-":o}:${r}`).join(" ");return`frame=${e} phase=${this.#D.phase} run=${this.#D.run} known=${this.#we.phase}/${this.#we.run} age=${this.#ce} ${this.#W?"film":"video"} period=${this.#R.toFixed(3)}
${t.join(" ")}
${s} dropped:${this.#pt}`}#Ft(e,t){const i=t-performance.timeOrigin;return Number.isFinite(i)&&i!==0?e+i:e}#Ti(e,t){const i=e.expectedDisplayTime;if(!Number.isFinite(i)||i<=0||!Number.isFinite(e.timeOrigin))return t;const s=this.#Ft(i,e.timeOrigin),r=Oe*Math.max(this.#S,this.#R);return s<t-r||s>t+r?t:s}#yi=(e,t)=>{if(!this.#F||this.#B)return;this.#St();const i=this.#Ft(e,t.timeOrigin),{frame:s,...r}=t;this.#Ee=s??this.#e;try{this.#Fi(i,r,s)}finally{this.#Ee=this.#e}this.#Ge()};#Fi(e,t,i){if(this.#E==="active"){this.#vi(e,t,i);return}this.#E!=="starting"&&this.#st(e,t)}ingestExternalFrame(e,t,i){this.#Ee=i;try{this.#st(e,t)}finally{this.#Ee=this.#e}}#st(e,t){const i=this.#le;if(this.#se(i)&&(this.#Ri(t.mediaTime),!!this.#se(i)&&t.width>0&&t.height>0)){let s=!1;if(!this.#Pe&&this.#e.seeking){const c=this.#e.buffered,E=this.#R>=j?this.#R/1e3:N/1e3;for(let g=0;g<c.length;g++)if(t.mediaTime>=c.start(g)&&t.mediaTime<c.end(g)&&Math.abs(t.mediaTime-this.#e.currentTime)<=E){s=!0;break}}if(s&&(this.#Pe=!0),(this.#A===0||this.#C===0)&&this.#si(t.width,t.height),!this.#se(i))return;if(this.#g&&!this.#g.interlaced){const c=performance.now();this.#Zt(c),this.#je=c;const E=this.#Wt(t,s);E&&this.#q(),this.#Jt(t.presentedFrames,E),this.#Z=t.mediaTime,this.#qe=t.presentedFrames,this.#Di(),this.#xe+=performance.now()-c,this.#te++,this.#ue++,this.#ei(c);return}const r=t.mediaTime-this.#Z,o=t.mozTiming,h=this.#Wt(t,s);h&&(this.#q(),this.#y=0,this.#R=0,this.#P.discontinuities++,this.#M(),this.#$());const l=this.#Jt(t.presentedFrames,h);if(this.#y>0&&t.mediaTime===this.#Z&&(!o||t.presentedFrames===this.#qe))return;const u=this.#X===B&&!this.#Ae;if(!h&&!u){const c=o?.periodMs??0;c>0?this.#qt(c*(this.#e.playbackRate||1)/1e3,1):this.#y>0&&r>0&&this.#qt(r,l+1)}const a=this.#Z;this.#Z=t.mediaTime,this.#qe=t.presentedFrames;const d=performance.now();this.#Zt(d),this.#je=d;const m=performance.now(),f=this.#Vt(!1);if(this.#ti(),this.#L&&!this.#fe&&!this.#r)try{this.#zt()}catch(c){this.#et(`film detector unavailable: ${c instanceof Error?c.message:String(c)}`)}if(!this.#se(i)){this.#z||this.#it(f);return}if(this.#L&&!this.#fe){if(this.#y===y&&l===0)try{this.#xi(),this.#bi(),this.#Ht(t.mediaTime)}catch(c){this.#et(`film detection failed: ${c instanceof Error?c.message:String(c)}`)}else if(l>0&&this.#y===y&&this.#G!==null){this.#$(),this.#X!==B&&(this.#X=B,this.#Ae=!0);try{this.#Ht(a+Z)}catch(c){this.#et(`film detection failed: ${c instanceof Error?c.message:String(c)}`)}}else this.#$();this.#Ze[this.#D.phase]=(this.#Ze[this.#D.phase]??0)+1,this.#W=this.#D.phase!==0&&this.#D.run>=M,this.#W&&this.#X===0&&(this.#G={mediaTime:t.mediaTime,phase:this.#D.phase}),this.#H&&(this.#Bt=this.#gi(t.presentedFrames))}if(!this.#se(i)){this.#z||this.#it(f);return}const v=this.#Ti(t,e)+this.#S;if(this.#W)if(this.#rt()){const c=this.#D.phase;if(c===G)this.#pt++,this.#V++;else{const E=this.#R*z/Ne,g=this.#_t(1,e,E),k=Xe[c]??0,Ye=g||this.#O===null?v+E:v+k*this.#R;this.#nt("film",!1,this.#Rt("film",Ye,E),E)}}else this.#re(!1,!1,null);else if(this.#J&&this.#rt()){const c=this.#R/2,g=this.#_t(2,e,c)||this.#O===null?v+c*2:v,k=this.#Rt("field",g,c);this.#nt("field",!1,k,c),this.#nt("field",!0,k+c,c)}else if(this.#rt()){const c=this.#R,g=this.#_t(1,e,c)||this.#O===null?v+c:v;this.#nt("frame",!1,this.#Rt("frame",g,c),c)||(this.#P.late++,this.#re(!1,!1,null))}else this.#P.late+=this.#s.length,this.#M(),this.#re(!1,!1,null);this.#Te=Math.max(this.#Te,this.#s.length),this.#it(f),this.#xe+=performance.now()-m,this.#te++,this.#ei(d)}}#se(e){return!this.#z&&this.#F&&e===this.#le}#Ri(e){const t=this.#le;let i;for(let o=this.#ve.length-1;o>=0;o--){const h=this.#ve[o];if(h.start<=e+1e-6){i=h;break}}if(i?.codedSize&&(i.codedSize.width!==this.#A||i.codedSize.height!==this.#C)&&this.#si(i.codedSize.width,i.codedSize.height),!this.#se(t))return;const s=i?.scan;if(!s||this.#g?.interlaced===s.interlaced&&this.#g.topFieldFirst===s.topFieldFirst)return;const r=this.#g?.interlaced;this.#g=s,this.#G===null&&(this.#y=0),this.#M(),this.#De()&&(r!==s.interlaced&&this.#G===null&&(this.#R=0),s.interlaced&&(this.#_||this.#E==="main")?this.#Xe():this.#wt(),this.#$(),s.interlaced&&r===!1&&this.#G!==null&&(this.#X=B,this.#Ae=!1))}#rt(){return this.#bt&&this.#R>0&&this.#h.length===S}#qt(e,t){const s=e*1e3/(this.#e.playbackRate||1)/t;s<j||s>N||(this.#R=this.#R>0&&s>this.#R*Le?this.#R+(s-this.#R)*Ce:s)}#nt(e,t,i,s){const r=this.#Kt();if(r===null)return!1;const o=this.#h[r];if(!o)return!1;for(this.#c=r;this.#s.length>0&&this.#s[0]?.slot===r;)this.#s.shift(),this.#P.late++;this.#re(!1,t,o.framebuffer);const h={slot:r,at:i,duration:s,cadence:e,phase:e==="film"?this.#D.phase:e==="field"?t?2:1:0,droppedBefore:this.#V};return this.#V=0,this.#s.push(h),this.#O=h,!0}#Rt(e,t,i){if(!(i>0))return t;const s=this.#O;if(s!==null&&s.cadence===e){const r=s.at+s.duration,o=t-r;if(Math.abs(o)<i){const h=Math.max(-Y,Math.min(Y,o*Ue));return r+h}}s!==null&&this.#P.resynced++;for(let r=this.#s.at(-1);r&&r.at>=t;)this.#s.pop(),this.#P.late++,r=this.#s.at(-1);return t}#_t(e,t,i){const s=this.#s.at(-1),r=(X+1)*Math.max(this.#S,i);if(s&&s.at-t>r)return this.#M(),this.#P.queueResetted++,!0;const o=Math.max(0,this.#s.length+e-X);let h=0,l=0;for(;l<o;){const u=this.#s.shift();if(!u)break;h+=u.duration,l++}for(const u of this.#s)u.at-=h;return this.#P.late+=l,!1}#Kt(){const e=this.#l?.kind==="texture"?this.#l.texture:null,t=new Set(this.#s.map(({slot:s})=>s));for(let s=1;s<=S;s++){const r=(this.#c+s)%S,o=this.#h[r];if(o&&o.texture!==e&&!t.has(r))return r}const i=this.#s[0];if(i){const s=this.#h[i.slot];if(s&&s.texture!==e)return i.slot}return null}#Xe(){this.#u===null&&(!this.#F||this.#B||(this.#I=0,this.#u=this.#Ce(this.#At)))}#wt(){this.#ht(this.#u),this.#u=null,this.#M()}#At=e=>{if(this.#u=null,!this.#F||this.#B)return;this.#_i(e);const t=this.#le;this.#o.flush(e),this.#se(t)&&(this.#E==="main"&&this.#Ai(this.#k,e),this.#u=this.#Ce(this.#At))};#_i(e){const t=e-this.#I;this.#I=e;const i=Math.max(1,Math.round(t/this.#S)),s=this.#k+i*this.#S,r=e-s;if(this.#k===0||t<=0||t>N||Math.abs(r)>this.#S/4){t>=1&&t<=N&&(this.#S=t),this.#k=e;return}this.#S+=r/i*Be,this.#k=s+r*Ie}#Qt(){const e=this.#_;if(e)return{frames:e,origin:performance.timeOrigin};const t=this.#n.ownerDocument?.defaultView??this.#e.ownerDocument?.defaultView??null;return t===null?{frames:Ve,origin:performance.timeOrigin}:{frames:t,origin:t.performance.timeOrigin}}#Ce(e){const{frames:t,origin:i}=this.#Qt(),s=t.requestAnimationFrame(r=>e(this.#Ft(r,i)));return{frames:t,handle:s}}#ht(e){e?.frames.cancelAnimationFrame(e.handle)}#St(){if(this.#_)return;this.#wi();const{frames:e}=this.#Qt(),t=this.#u!==null&&this.#u.frames!==e,i=this.#d!==null&&this.#d.frames!==e;!t&&!i||(this.#I=0,t&&(this.#ht(this.#u),this.#u=this.#Ce(this.#At)),i&&(this.#ht(this.#d),this.#d=this.#Ce(this.#Dt)))}#wi(){const e=this.#_?null:this.#n.ownerDocument??null;e!==this.#v&&(this.#v?.removeEventListener("visibilitychange",this.#kt),this.#v=e,e?.addEventListener("visibilitychange",this.#kt),this.#w?.disconnect(),e&&this.#w?.observe(e,{childList:!0,subtree:!0}))}#kt=()=>{this.#z||this.#St()};#ot(){this.#_||this.#d!==null||!this.#o.captureDriven||!this.#F||this.#B||(this.#d=this.#Ce(this.#Dt))}#jt(){this.#ht(this.#d),this.#d=null}#Dt=e=>{if(this.#d=null,!this.#F||this.#B)return;const t=this.#le;this.#o.flush(e),this.#se(t)&&this.#o.captureDriven&&(this.#d=this.#Ce(this.#Dt))};#Ai(e,t){const i=this.#S/2,s=l=>{const u=l.at+this.#Ct(l)-e;return u<=i-J?!0:u>i+J?!1:this.#He>0};for(;this.#s[1]&&s(this.#s[1]);)this.#P.late++,this.#s.shift();const r=this.#s[0];if(!r||!s(r)){r&&this.#Si(r,e);return}this.#s.shift(),this.#He=r.at+this.#Ct(r)-e,this.#oe=r;const o=performance.now(),h=this.#Vt(!0);this.#Yt(r.slot),this.#it(h),this.#ge+=performance.now()-o,this.#ue++,this.#H&&this.#ki(r,t),this.#he=t}#Ct(e){return this.#N?.wants(e.cadence)?e.duration:0}#Si(e,t){const i=this.#N,s=this.#oe;if(!i||!s||this.#_||s.cadence!==e.cadence||!i.wants(e.cadence))return;const r=this.#h[s.slot],o=this.#h[e.slot],h=this.#l;if(!r||!o||h?.kind!=="texture"||h.texture!==r.texture)return;const l=e.at-s.at;if(l<=0||l>s.duration*1.5)return;const u=(t-this.#Ct(s)-s.at)/l;if(u<=0||u>=1)return;const a=this.#i,d=performance.now(),m=this.#Me?this.#oi():null,f=m?.framebuffer??null;let p=!1;try{(this.#Q?.previous!==s||this.#Q.next!==e)&&(i.pair(a,r.texture,o.texture,this.#A,this.#C),this.#Q={previous:s,next:e}),a.bindFramebuffer(a.FRAMEBUFFER,f),p=i.draw(a,u,this.#A,this.#C,f)}catch(v){console.warn("yadif: the interpolator failed",v),this.#N=null,this.#Q=null}p&&(m&&this.#Mt(m.texture,!1),this.#K(!0),this.#ae++,this.#ge+=performance.now()-d,this.#ue++)}#ki(e,t){const i=this.#he===0?0:t-this.#he,s=i/this.#S,r=e.cadence==="film"?`phase ${e.phase}`:e.cadence==="field"?`field ${e.phase}`:"frame",o=e.phase===0?"duplicate":`phase ${G}`,h=e.droppedBefore>0?`, ${o} dropped before it`+(e.droppedBefore>1?` (${e.droppedBefore})`:""):"";console.log(`yadif: +${i.toFixed(2)} ms (${s.toFixed(2)} refreshes) ${e.cadence} ${r}, due ${(e.at-t).toFixed(2)} ms${h}`)}#Yt(e){const t=this.#h[e];t&&this.#at(t.texture)}#Di(){this.#ti();const e=this.#a[this.#U];e&&this.#at(e,!0),this.#G===null&&(this.#y=0)}#K(e){if(this.#_){this.#_.onVisibility(e);return}this.#n.style.visibility=e?"visible":"hidden"}#at(e,t=!1,i=!0){this.#Mt(e,t),this.#l={kind:"texture",texture:e,flip:t},this.#K(!0),i&&this.#ae++}#Mt(e,t){const i=this.#i,s=this.#j,r=this.#Me;if(s&&r){i.bindFramebuffer(i.FRAMEBUFFER,null);let o=!1;try{o=s.draw(i,e,t,this.#A,this.#C,r.width,r.height)}catch(h){console.warn("yadif: the scaler failed; showing pictures as they are",h)}if(o)return;this.#hi()}i.bindFramebuffer(i.FRAMEBUFFER,null),i.useProgram(this.#T),i.activeTexture(i.TEXTURE0),i.bindTexture(i.TEXTURE_2D,e),i.uniform1i(this.#b,0),i.uniform1i(this.#x,t?1:0),i.viewport(0,0,this.#A,this.#C),i.drawArrays(i.TRIANGLES,0,3)}#Jt(e,t){let i=0;return this.#Ie!==0&&!t&&(i=Math.max(0,e-this.#Ie-1),this.#P.missed+=i),this.#Ie=e,i}#Zt(e){e-this.#je<=Q||(this.#Ye=e,this.#te=0,this.#xe=0,this.#ue=0,this.#ge=0,this.#Te=0,this.#ae=0,this.#Oe=0,this.#Re=0,this.#Ne=0,this.#_e=0)}#ei(e){const t=e-this.#Ye;if(t<Q)return;const i=this.#rt()&&(this.#J||this.#W||(this.#N?.wants("frame")??!1))?this.#ue:this.#te,s=this.#te?(this.#xe+this.#ge)/this.#te:0;let r;this.#ye!=null&&(r=0,this.#Re!==0&&(r+=this.#Oe/1e6/this.#Re),this.#_e!==0&&(r+=this.#Ne/1e6/this.#_e/2));const o={...this.#P,dropped:this.#e.getVideoPlaybackQuality?.().droppedVideoFrames??0,fps:i*1e3/t,frameMs:s,maxQueuedFields:this.#Te,outputFps:this.#ae*1e3/t,gpuMs:r,film:this.#W,filmError:this.#fe};this.dispatchEvent(new CustomEvent("stats",{detail:o})),this.#ut?.(o),this.#Ye=e,this.#te=0,this.#xe=0,this.#ue=0,this.#ge=0,this.#Te=0,this.#ae=0,this.#Oe=0,this.#Re=0,this.#Ne=0,this.#_e=0}#ti(){const e=this.#i;this.#U=(this.#U+1)%y,e.bindTexture(e.TEXTURE_2D,this.#a[this.#U]??null),e.texImage2D(e.TEXTURE_2D,0,e.RGBA,e.RGBA,e.UNSIGNED_BYTE,this.#Ee),this.#y=Math.min(this.#y+1,y)}#re(e,t,i,s=!0){if(this.#y===0||this.#B)return;const r=i===null&&this.#Me?this.#oi():null,o=i===null;r&&(i=r.framebuffer),s&&(this.#y===y&&!e?this.#P.filtered++:this.#P.degraded++);const h=this.#i,{prev:l,cur:u,next:a}=this.#ii(e);h.bindFramebuffer(h.FRAMEBUFFER,i),h.useProgram(this.#m);for(const[v,c]of[l,u,a].entries())h.activeTexture(h.TEXTURE0+v),h.bindTexture(h.TEXTURE_2D,this.#a[c]??null);h.uniform1i(this.#f.prev,0),h.uniform1i(this.#f.cur,1),h.uniform1i(this.#f.next,2);const d=this.#L?this.#r?.texture??null:null,m=this.#L?this.#r?.combTexture??null:null,f=d!==null&&m!==null;d!==null&&m!==null&&(h.activeTexture(h.TEXTURE0+3),h.bindTexture(h.TEXTURE_2D,d),h.uniform1i(this.#f.fieldMetrics,3),h.activeTexture(h.TEXTURE0+4),h.bindTexture(h.TEXTURE_2D,m),h.uniform1i(this.#f.comb,4)),h.uniform2i(this.#f.size,this.#A,this.#C);const p=this.#It?0:1;h.uniform1i(this.#f.parity,t?1-p:p),h.uniform1i(this.#f.tff,this.#It?1:0),h.uniform1i(this.#f.second,t?1:0),h.uniform1i(this.#f.spatialCheck,this.#pe?1:0),h.uniform1i(this.#f.debug,this.#H?1:0),h.uniform1i(this.#f.film,f?1:0),h.uniform1i(this.#f.phase,this.#D.phase),h.viewport(0,0,this.#A,this.#C),h.drawArrays(h.TRIANGLES,0,3),this.#H&&f&&this.#Ei(this.#Bt,0,90),r&&this.#Mt(r.texture,!1),o&&(this.#l={kind:"yadif",flush:e,second:t},this.#K(!0),s&&this.#ae++)}#ii(e){const t=i=>(this.#U+y-i)%y;return this.#y===1?{prev:this.#U,cur:this.#U,next:this.#U}:e?{prev:t(1),cur:this.#U,next:this.#U}:this.#y===2?{prev:t(1),cur:t(1),next:this.#U}:{prev:t(2),cur:t(1),next:this.#U}}#$e(){if(this.#St(),!this.#me)return;const e=this.#e,t=e.videoWidth,i=e.videoHeight;if(t===0||i===0)return;const s=Math.min(e.offsetWidth/t,e.offsetHeight/i),r=t*s,o=i*s;this.#n.style.left=`${e.offsetLeft+(e.offsetWidth-r)/2}px`,this.#n.style.top=`${e.offsetTop+(e.offsetHeight-o)/2}px`,this.#n.style.width=`${r}px`,this.#n.style.height=`${o}px`}#si(e,t){const i=this.#i;this.#A=e,this.#C=t,this.#y=0,this.#q(),this.#l=null,this.#Lt(),this.#Pt(),this.#M(),this.#$e();for(const s of this.#a)i.deleteTexture(s);this.#a=[];for(let s=0;s<y;s++){const r=i.createTexture();i.bindTexture(i.TEXTURE_2D,r),i.texParameteri(i.TEXTURE_2D,i.TEXTURE_MIN_FILTER,i.NEAREST),i.texParameteri(i.TEXTURE_2D,i.TEXTURE_MAG_FILTER,i.NEAREST),i.texParameteri(i.TEXTURE_2D,i.TEXTURE_WRAP_S,i.CLAMP_TO_EDGE),i.texParameteri(i.TEXTURE_2D,i.TEXTURE_WRAP_T,i.CLAMP_TO_EDGE),i.texImage2D(i.TEXTURE_2D,0,i.RGBA,e,t,0,i.RGBA,i.UNSIGNED_BYTE,null),this.#a.push(r)}this.#Ve(),this.#bt&&this.#ri(),this.#r?.resize(e,t),this.#De()}#ri(){const e=this.#i;if(!(this.#h.length===S||this.#A===0)){this.#Ve();for(let t=0;t<S;t++){const i=e.createTexture();e.bindTexture(e.TEXTURE_2D,i),e.texParameteri(e.TEXTURE_2D,e.TEXTURE_MIN_FILTER,e.NEAREST),e.texParameteri(e.TEXTURE_2D,e.TEXTURE_MAG_FILTER,e.NEAREST),e.texParameteri(e.TEXTURE_2D,e.TEXTURE_WRAP_S,e.CLAMP_TO_EDGE),e.texParameteri(e.TEXTURE_2D,e.TEXTURE_WRAP_T,e.CLAMP_TO_EDGE),e.texImage2D(e.TEXTURE_2D,0,e.RGBA,this.#A,this.#C,0,e.RGBA,e.UNSIGNED_BYTE,null);const s=e.createFramebuffer();e.bindFramebuffer(e.FRAMEBUFFER,s),e.framebufferTexture2D(e.FRAMEBUFFER,e.COLOR_ATTACHMENT0,e.TEXTURE_2D,i,0);const r=e.checkFramebufferStatus(e.FRAMEBUFFER)===e.FRAMEBUFFER_COMPLETE;if(e.bindFramebuffer(e.FRAMEBUFFER,null),!r){e.deleteFramebuffer(s),e.deleteTexture(i),this.#Ve();return}this.#h.push({texture:i,framebuffer:s})}this.#c=S-1}}#Ve(){const e=this.#i,t=this.#l?.kind==="texture"?this.#l.texture:null;this.#h.some(i=>i.texture===t)&&(this.#l=null);for(const{texture:i,framebuffer:s}of this.#h)e.deleteFramebuffer(s),e.deleteTexture(i);this.#h=[],this.#M()}#Ci(){if(this.#me)return;const e=this.#e.parentElement;if(!e)return;const t=document.createElement("div");t.style.cssText="position:relative;display:inline-block;line-height:0;max-width:100%",e.insertBefore(t,this.#e),t.appendChild(this.#e),t.appendChild(this.#n),this.#me=t,this.#lt?.observe(this.#e);try{this.#We?.observe(this.#n,{box:"device-pixel-content-box"})}catch{this.#We?.observe(this.#n)}this.#$e()}#Mi(){if(this.#_)return;const e=this.#me;this.#me=null,this.#lt?.disconnect(),this.#We?.disconnect(),this.#n.remove(),e?.parentElement&&(e.parentElement.insertBefore(this.#e,e),e.remove())}#ni=()=>this.#$e();#Pt(){const e=this.#A,t=this.#C;if(e===0||t===0||this.#B||this.#z)return;let i=null;if(this.#j&&!this.#_&&this.#E==="main"&&this.#de&&this.#de.width>0&&this.#de.height>0)try{i=this.#j.size(this.#i,e,t,this.#de.width,this.#de.height)}catch(h){console.warn("yadif: the scaler failed; showing pictures as they are",h),this.#j=null}this.#Me=i;const s=i??{width:e,height:t},r=this.#t,o=r.width!==s.width||r.height!==s.height;o&&(r.width=s.width,r.height=s.height),i||this.#Lt(),(o||i)&&this.#Pi()}#Pi(){const e=this.#l;!this.#F||this.#B||!e||(e.kind==="texture"?this.#at(e.texture,e.flip,!1):this.#re(e.flush,e.second,null,!1))}#hi(){this.#j=null,this.#Me=null,this.#t.width=this.#A,this.#t.height=this.#C}#oi(){if(this.#Y)return this.#Y;const e=this.#i,t=e.createTexture();e.bindTexture(e.TEXTURE_2D,t),e.texParameteri(e.TEXTURE_2D,e.TEXTURE_MIN_FILTER,e.NEAREST),e.texParameteri(e.TEXTURE_2D,e.TEXTURE_MAG_FILTER,e.NEAREST),e.texParameteri(e.TEXTURE_2D,e.TEXTURE_WRAP_S,e.CLAMP_TO_EDGE),e.texParameteri(e.TEXTURE_2D,e.TEXTURE_WRAP_T,e.CLAMP_TO_EDGE),e.texImage2D(e.TEXTURE_2D,0,e.RGBA,this.#A,this.#C,0,e.RGBA,e.UNSIGNED_BYTE,null);const i=e.createFramebuffer();e.bindFramebuffer(e.FRAMEBUFFER,i),e.framebufferTexture2D(e.FRAMEBUFFER,e.COLOR_ATTACHMENT0,e.TEXTURE_2D,t,0);const s=e.checkFramebufferStatus(e.FRAMEBUFFER)===e.FRAMEBUFFER_COMPLETE;return e.bindFramebuffer(e.FRAMEBUFFER,null),s?(this.#Y={texture:t,framebuffer:i},this.#Y):(e.deleteFramebuffer(i),e.deleteTexture(t),this.#hi(),null)}#Lt(){this.#Y&&(this.#i.deleteFramebuffer(this.#Y.framebuffer),this.#i.deleteTexture(this.#Y.texture),this.#Y=null)}#Ut(e){return!this.#p||this.#E==="main"?!1:(this.#p.postMessage({type:"event",name:e,video:this.#yt()}),!0)}#ai=()=>{if(this.#Ut("emptied")){this.#ie(),this.#K(!1);return}this.#y=0,this.#Z=0,this.#qe=0,this.#M(),this.#q(),this.#$(),this.#R=0,this.#li(),this.#l=null,this.#K(!1)};#li(){this.#P={filtered:0,missed:0,degraded:0,discontinuities:0,resynced:0,late:0,queueResetted:0},this.#Ze.fill(0),this.#pt=0,this.#Ie=0,this.#Ye=0,this.#je=0,this.#te=0,this.#xe=0,this.#ue=0,this.#ge=0,this.#Te=0,this.#ae=0,this.#M(),this.#Oe=0,this.#Re=0,this.#Ne=0,this.#_e=0}#ui=()=>{if(this.#Ut("seeking")){this.#ie();return}this.#Pe=!1};#ne=e=>{if(e.type==="ratechange"&&(this.#o.captureDriven?this.#ot():this.#jt()),(e.type==="pause"||e.type==="ended"||e.type==="seeked"||e.type==="ratechange")&&this.#Ut(e.type)){this.#ie();return}if(this.#q(),e.type==="seeked"){const s=this.#Pe;if(this.#Pe=!1,s)return;this.#y=0,this.#M(),this.#$(),this.#l=null,this.#K(!1);return}const t=e.type==="ratechange";t&&(this.#R=0,this.#Z=this.#e.currentTime),this.#M();const i=this.#g?.interlaced===!1;if(this.#F&&this.#y>0&&!i){const s=this.#Kt(),r=s===null?void 0:this.#h[s];s!==null&&r?(this.#c=s,this.#re(!0,!1,r.framebuffer),this.#Yt(s)):this.#re(!0,!1,null)}t&&(this.#y=0,this.#Ie=0,this.#$())};#ci=e=>{if(e.preventDefault(),this.#_){this.#_.onFailure("the deinterlacer WebGL context was lost");return}this.#E!=="active"&&(this.#B=!0,this.#Tt("the deinterlacer WebGL context was lost"),this.stop())}}function We(n,e,t,i,s,r,o){return new He(n,t,{canvas:e,onFailure:i,onVisibility:s,requestAnimationFrame:r,cancelAnimationFrame:o})}function ee(n,e){const t=n.createProgram(),i=te(n,n.VERTEX_SHADER,Pe),s=te(n,n.FRAGMENT_SHADER,e);if(n.attachShader(t,i),n.attachShader(t,s),n.linkProgram(t),n.deleteShader(i),n.deleteShader(s),!n.getProgramParameter(t,n.LINK_STATUS)){const r=n.getProgramInfoLog(t);throw n.deleteProgram(t),new Error(`the deinterlacer failed to link: ${r??"no reason given"}`)}return t}function te(n,e,t){const i=n.createShader(e);if(!i)throw new Error("the deinterlacer could not create a shader");if(n.shaderSource(i,t),n.compileShader(i),!n.getShaderParameter(i,n.COMPILE_STATUS)){const s=n.getShaderInfoLog(i);throw n.deleteShader(i),new Error(`the deinterlacer failed to compile: ${s??"no reason given"}`)}return i}const D=self;class qe extends EventTarget{currentTime=0;playbackRate=1;seeking=!1;paused=!0;ended=!1;readyState=0;videoWidth=0;videoHeight=0;parentElement=null;offsetWidth=0;offsetHeight=0;offsetLeft=0;offsetTop=0;#t=[];update(e){this.currentTime=e.currentTime,this.playbackRate=e.playbackRate,this.seeking=e.seeking,this.paused=e.paused,this.ended=e.ended,this.readyState=e.readyState,this.videoWidth=e.videoWidth,this.videoHeight=e.videoHeight,this.#t=e.buffered}get buffered(){return{length:this.#t.length,start:e=>{const t=this.#t[e];if(!t)throw new DOMException("Invalid range index","IndexSizeError");return t.start},end:e=>{const t=this.#t[e];if(!t)throw new DOMException("Invalid range index","IndexSizeError");return t.end}}}getVideoPlaybackQuality(){return{creationTime:performance.now(),droppedVideoFrames:0,totalVideoFrames:0,corruptedVideoFrames:0}}requestVideoFrameCallback(){return 0}cancelVideoFrameCallback(){}}let T=null,x=null,ie=!1;function Ke(n){return D.requestAnimationFrame(n)}function Qe(n){D.cancelAnimationFrame(n)}function R(n,e=[]){D.postMessage(n,e)}function je(n,e,t){n.doubleRate=e.doubleRate,n.spatialCheck=e.spatialCheck,(n.film!==e.film||t==="film")&&(n.film=e.film),n.debug=e.debug}D.onmessage=n=>{const e=n.data;try{if(e.type==="initialize"){if(typeof D.requestAnimationFrame!="function")throw new Error("requestAnimationFrame is unavailable in this Worker");T=new qe,T.update(e.video),x=We(T,e.canvas,e.options,i=>{ie||R({type:"failed",message:i})},i=>R({type:"visibility",visible:i}),Ke,Qe);let t=0;x.addEventListener("failure",()=>t++),x.addEventListener("stats",i=>{const{dropped:s,...r}=i.detail;R({type:"stats",stats:r,filmFailure:t})}),x.scan=e.scan,x.videoTimeline=e.videoTimeline,x.enabled=e.enabled,R({type:"ready"});return}if(!T||!x)return;switch(e.type){case"frame":T.update(e.video);try{x.ingestExternalFrame(performance.now(),e.metadata,e.frame)}finally{e.frame.close(),R({type:"consumed",id:e.id})}break;case"settings":je(x,e.options,e.retryFilm);break;case"scan":x.scan=e.scan;break;case"timeline":x.videoTimeline=e.videoTimeline;break;case"enabled":x.enabled=e.enabled;break;case"event":T.update(e.video),T.dispatchEvent(new Event(e.name));break;case"capture":T.videoWidth=e.width,T.videoHeight=e.height,x.capture().then(t=>R({type:"capture",id:e.id,image:t},[t])).catch(()=>R({type:"capture",id:e.id,image:null}));break;case"destroy":ie=!0,x.destroy(),x=null,T=null,D.close();break}}catch(t){const i=t instanceof Error?t.message:String(t);R({type:"failed",message:i})}}})();
