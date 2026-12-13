// What the libraries expect to find as globals and goja does not have.
var crypto = { subtle: {}, getRandomValues: function (a) { for (var i = 0; i < a.length; i++) a[i] = (Math.random() * 256) | 0; return a; } };
var Intl = {
  NumberFormat: function () { return { format: String }; },
  DateTimeFormat: function () { return { format: String, resolvedOptions: function () { return { timeZone: 'UTC' }; } }; },
  Collator: function () { return { compare: function (a, b) { return a < b ? -1 : a > b ? 1 : 0; } }; }
};
function TextEncoder() {}
TextEncoder.prototype.encode = function (s) {
  var u = unescape(encodeURIComponent(s)), a = new Uint8Array(u.length);
  for (var i = 0; i < u.length; i++) a[i] = u.charCodeAt(i);
  return a;
};
function TextDecoder() {}
TextDecoder.prototype.decode = function (a) {
  var s = '';
  for (var i = 0; a && i < a.length; i++) s += String.fromCharCode(a[i]);
  return decodeURIComponent(escape(s));
};
function setTimeout(f) { var args = [].slice.call(arguments, 2); Promise.resolve().then(function () { f.apply(null, args); }); return 0; }
function setImmediate(f) { var args = [].slice.call(arguments, 1); Promise.resolve().then(function () { f.apply(null, args); }); return 0; }
function clearTimeout() {}
function clearImmediate() {}
var B64 = 'ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/';
function btoa(s) {
  var out = '';
  for (var i = 0; i < s.length; i += 3) {
    var n = (s.charCodeAt(i) << 16) | (s.charCodeAt(i + 1) << 8) | s.charCodeAt(i + 2);
    out += B64[(n >> 18) & 63] + B64[(n >> 12) & 63] + (i + 1 < s.length ? B64[(n >> 6) & 63] : '=') + (i + 2 < s.length ? B64[n & 63] : '=');
  }
  return out;
}
function atob(s) {
  var out = '', bits = 0, n = 0;
  s = String(s).replace(/[\s=]/g, '');
  for (var i = 0; i < s.length; i++) {
    n = (n << 6) | B64.indexOf(s[i]);
    bits += 6;
    if (bits >= 8) { bits -= 8; out += String.fromCharCode((n >> bits) & 255); }
  }
  return out;
}
