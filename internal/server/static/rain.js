'use strict';

// Rain for the street map, with or without the radar's squares.
//
// What gets smoothed is the level of the rain, not its colour: halfway between
// two of the legend's colours is often one that is not in it, or is elsewhere.
// Smooth rain has only the legend's colours, and the right one at the middle of
// every square. Realistic rain also has ragged edges and patches, which are
// noise: they look the part but are not measured. They move nothing by more
// than half a square, or half a level.

const rainGrid = 33; // points across and down the screen at which places are given

const rainVertexShader = `#version 300 es
in vec2 place; // in image pixels
out vec2 at;
void main() {
  vec2 screen = vec2(gl_VertexID % ${rainGrid}, gl_VertexID / ${rainGrid}) / ${rainGrid - 1}.0;
  gl_Position = vec4(screen.x * 2.0 - 1.0, 1.0 - screen.y * 2.0, 0, 1);
  at = place;
}`;

const rainFragmentShader = `#version 300 es
precision highp float;
precision highp int;
in vec2 at;
out vec4 colour;
uniform sampler2D cells; // red is the level, green whether there is rain
uniform vec3 colours[32];
uniform float levels, cell, imageSize, bannerHeight, kmPerPixel;
uniform bool squares, realistic;

// The usual family of cubic filters. (0, 1/2) goes through every value, and
// (1/3, 1/3) is rounder.
vec4 cubic(float x, float b, float c) {
  vec4 d = vec4(1.0 + x, x, 1.0 - x, 2.0 - x);
  vec4 near = ((12.0 - 9.0 * b - 6.0 * c) * d + (-18.0 + 12.0 * b + 6.0 * c)) * d * d + (6.0 - 2.0 * b);
  vec4 far = (((-b - 6.0 * c) * d + (6.0 * b + 30.0 * c)) * d + (-12.0 * b - 48.0 * c)) * d + (8.0 * b + 24.0 * c);
  return vec4(far.x, near.y, near.z, far.w) / 6.0;
}

// The level, counting from 0, and how much of what is around is rain.
vec2 rainAt(vec2 p) {
  p = p / cell - 0.5;
  ivec2 corner = ivec2(floor(p)), last = textureSize(cells, 0) - 1;
  vec2 f = fract(p);
  vec4 lx = cubic(f.x, 0.0, 0.5), ly = cubic(f.y, 0.0, 0.5);
  vec4 wx = cubic(f.x, 1.0 / 3.0, 1.0 / 3.0), wy = cubic(f.y, 1.0 / 3.0, 1.0 / 3.0);
  float level = 0.0, wet = 0.0, low = 255.0, high = 0.0;
  for (int y = 0; y < 4; y++) {
    for (int x = 0; x < 4; x++) {
      vec2 c = texelFetch(cells, clamp(corner + ivec2(x, y) - 1, ivec2(0), last), 0).rg * 255.0;
      level += lx[x] * ly[y] * c.r;
      wet += wx[x] * wy[y] * step(0.5, c.g);
      low = min(low, c.r);
      high = max(high, c.r);
    }
  }
  return vec2(clamp(level, low, high), wet);
}

vec2 slope(ivec2 i, uint seed) {
  uvec2 u = uvec2(i);
  uint h = (u.x * 0x9E3779B1u) ^ (u.y * 0x85EBCA77u) ^ (seed * 0xC2B2AE3Du);
  h = (h ^ (h >> 15)) * 0x2C1B3C6Du;
  h = (h ^ (h >> 12)) * 0x297A2D39u;
  float angle = float((h ^ (h >> 15)) >> 8) * (6.2831853 / 16777216.0);
  return vec2(cos(angle), sin(angle));
}

float noise(vec2 p, uint seed) {
  ivec2 i = ivec2(floor(p));
  vec2 f = fract(p), s = f * f * f * (f * (f * 6.0 - 15.0) + 10.0);
  return mix(
    mix(dot(slope(i, seed), f), dot(slope(i + ivec2(1, 0), seed), f - vec2(1, 0)), s.x),
    mix(dot(slope(i + ivec2(0, 1), seed), f - vec2(0, 1)), dot(slope(i + 1, seed), f - 1.0), s.x), s.y);
}

// Noise at every size from a few squares down to a few of the screen's pixels,
// so there is more of it the further in the map is zoomed. It is fixed to the
// ground. Nearly always within -1 to 1.
float detail(vec2 km, float size, float screenPixel, uint seed) {
  float sum = 0.0, strength = 1.0;
  for (uint i = 0u; i < 12u; i++) {
    float visible = clamp(size / screenPixel / 3.0 - 1.0, 0.0, 1.0);
    if (visible == 0.0) break;
    sum += strength * visible * noise(km / size, seed + i * 16u);
    size *= 0.5;
    strength *= 0.55;
  }
  return sum;
}

void main() {
  vec2 perScreenPixel = fwidth(at);
  if (at.x < 0.0 || at.x >= imageSize || at.y < bannerHeight || at.y >= imageSize) discard;
  if (squares) {
    vec2 rain = texelFetch(cells, ivec2(at / cell), 0).rg * 255.0;
    colour = vec4(colours[int(rain.x + 0.5)], 1) * step(0.5, rain.y);
    return;
  }
  if (!realistic) {
    vec2 rain = rainAt(at);
    float band = floor(rain.x), soft = max(fwidth(rain.x), 1e-4);
    float next = clamp((rain.x - band - 0.5) / soft + 0.5, 0.0, 1.0);
    vec3 c = mix(colours[int(band)], colours[int(min(band + 1.0, levels - 1.0))], next);
    float there = clamp((rain.y - 0.5) / max(fwidth(rain.y), 1e-4) + 0.5, 0.0, 1.0);
    colour = vec4(c, 1) * there;
    return;
  }
  vec2 km = (at - imageSize / 2.0) * kmPerPixel;
  float size = cell * kmPerPixel, screenPixel = max(perScreenPixel.x, perScreenPixel.y) * kmPerPixel;
  vec2 astray = vec2(detail(km, size * 2.0, screenPixel, 1u), detail(km, size * 2.0, screenPixel, 2u));
  vec2 rain = rainAt(at + clamp(0.8 * astray, -0.5, 0.5) * cell);
  float patches = detail(km, size, screenPixel, 3u);
  float level = clamp(rain.x + clamp(0.7 * patches, -0.4, 0.4), 0.0, levels - 1.0);
  vec3 c = mix(colours[int(level)], colours[int(min(level + 1.0, levels - 1.0))], fract(level));
  float there = smoothstep(0.25, 0.65, rain.y + 0.2 * patches);
  colour = vec4(c, 1) * there * mix(0.8, 1.0, min(level / 4.0, 1.0));
}`;

class RainPainter {
  constructor() {
    this.canvas = document.createElement('canvas');
    const gl = this.gl = this.canvas.getContext('webgl2');
    if (!gl) throw new Error('no WebGL 2');
    const program = gl.createProgram();
    for (const [type, source] of [[gl.VERTEX_SHADER, rainVertexShader], [gl.FRAGMENT_SHADER, rainFragmentShader]]) {
      const shader = gl.createShader(type);
      gl.shaderSource(shader, source);
      gl.compileShader(shader);
      if (!gl.getShaderParameter(shader, gl.COMPILE_STATUS)) throw new Error(gl.getShaderInfoLog(shader));
      gl.attachShader(program, shader);
    }
    gl.linkProgram(program);
    if (!gl.getProgramParameter(program, gl.LINK_STATUS)) throw new Error(gl.getProgramInfoLog(program));
    gl.useProgram(program);
    this.uniform = name => gl.getUniformLocation(program, name);

    gl.bindBuffer(gl.ARRAY_BUFFER, gl.createBuffer());
    const place = gl.getAttribLocation(program, 'place');
    gl.enableVertexAttribArray(place);
    gl.vertexAttribPointer(place, 2, gl.FLOAT, false, 0, 0);

    const corners = [];
    for (let y = 0; y < rainGrid - 1; y++) {
      for (let x = 0; x < rainGrid - 1; x++) {
        const i = y * rainGrid + x;
        corners.push(i, i + 1, i + rainGrid, i + 1, i + rainGrid, i + rainGrid + 1);
      }
    }
    this.corners = corners.length;
    gl.bindBuffer(gl.ELEMENT_ARRAY_BUFFER, gl.createBuffer());
    gl.bufferData(gl.ELEMENT_ARRAY_BUFFER, new Uint16Array(corners), gl.STATIC_DRAW);

    gl.bindTexture(gl.TEXTURE_2D, gl.createTexture());
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MIN_FILTER, gl.NEAREST);
    gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MAG_FILTER, gl.NEAREST);
    gl.pixelStorei(gl.UNPACK_ALIGNMENT, 1);
  }

  // paint draws on this.canvas, to be copied from there at once. places are the
  // image pixels under a grid of points on the screen.
  paint({ width, height, places, colours, cells, cell, kmPerPixel, style }) {
    const { gl, uniform } = this;
    if (this.canvas.width !== width || this.canvas.height !== height) Object.assign(this.canvas, { width, height });
    gl.viewport(0, 0, width, height);
    gl.clearColor(0, 0, 0, 0);
    gl.clear(gl.COLOR_BUFFER_BIT);
    gl.bufferData(gl.ARRAY_BUFFER, places, gl.DYNAMIC_DRAW);
    const across = imageSize / cell;
    gl.texImage2D(gl.TEXTURE_2D, 0, gl.RG8, across, across, 0, gl.RG, gl.UNSIGNED_BYTE, cells);
    gl.uniform3fv(uniform('colours'), colours.flat().map(v => v / 255));
    for (const [name, value] of Object.entries({ levels: colours.length, cell, imageSize, bannerHeight, kmPerPixel })) {
      gl.uniform1f(uniform(name), value);
    }
    gl.uniform1i(uniform('squares'), style === 'squares');
    gl.uniform1i(uniform('realistic'), style === 'realistic');
    gl.drawElements(gl.TRIANGLES, this.corners, gl.UNSIGNED_SHORT, 0);
  }
}

let painter; // the RainPainter, or null if there cannot be one

// rainPainter returns null where it is not possible, and squares will have to do.
function rainPainter() {
  if (painter?.gl.isContextLost()) painter = undefined; // such as after the computer slept
  if (painter === undefined) {
    try {
      painter = new RainPainter();
    } catch (e) {
      console.warn('Rain will be squares:', e.message);
      painter = null;
    }
  }
  return painter;
}

const cellsOf = new WeakMap(); // by img element

// rainCells returns two bytes for each of the radar's squares: its level, and 1
// if there is rain. Squares just outside the rain have the level of those next
// to them, so that it does not seem to ease off towards the edge.
function rainCells(img, colours, cell) {
  if (cellsOf.has(img)) return cellsOf.get(img);
  const pixels = new Uint8Array(radarColours(img).buffer);
  const across = imageSize / cell;
  const cells = new Uint8Array(2 * across * across);
  const known = new Map(); // level by colour; there are few
  for (let i = 0; i < imageSize * imageSize; i++) {
    if (pixels[4 * i + 3] !== 255) continue;
    const rgb = pixels.subarray(4 * i, 4 * i + 3);
    const key = rgb[0] << 16 | rgb[1] << 8 | rgb[2];
    if (!known.has(key)) known.set(key, levelOf(rgb, colours));
    const level = known.get(key);
    if (level < 0) continue;
    // Captions can hide some of a square's pixels.
    const to = 2 * (Math.floor(i / imageSize / cell) * across + Math.floor(i % imageSize / cell));
    cells[to] = Math.max(cells[to], level);
    cells[to + 1] = 1;
  }

  const edge = new Set();
  const around = [-across - 1, -across, -across + 1, -1, 1, across - 1, across, across + 1];
  const filled = Uint8Array.from({ length: across * across }, (_, i) => cells[2 * i + 1]);
  for (let pass = 0; pass < 2; pass++) { // as far as the shader looks
    edge.clear();
    for (let i = 0; i < filled.length; i++) {
      if (filled[i]) for (const by of around) if (filled[i + by] === 0) edge.add(i + by);
    }
    const levels = [...edge].map(i => {
      const near = around.filter(by => filled[i + by]).map(by => cells[2 * (i + by)]);
      return [i, Math.round(near.reduce((a, b) => a + b) / near.length)];
    });
    for (const [i, level] of levels) {
      cells[2 * i] = level;
      filled[i] = 1;
    }
  }
  cellsOf.set(img, cells);
  return cells;
}

// levelOf returns which level a colour stands for, or -1 if none. Some of the
// Bureau's images are a shade off their legend.
function levelOf(rgb, colours) {
  const off = colours.map(c => Math.max(...c.map((v, i) => Math.abs(v - rgb[i]))));
  const best = Math.min(...off);
  return best <= 12 ? off.indexOf(best) : -1;
}
