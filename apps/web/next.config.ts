import type { NextConfig } from "next";
const config: NextConfig = {
 output: "standalone",
 // Keep the verified standalone tree immutable when serving route cache entries.
 experimental: {isrFlushToDisk: false},
 poweredByHeader: false,
 async headers() {return [{source:"/:path*",headers:[
  {key:"X-Content-Type-Options",value:"nosniff"},
  {key:"X-Frame-Options",value:"DENY"},
  {key:"Content-Security-Policy",value:"base-uri 'none'; object-src 'none'; frame-ancestors 'none'; form-action 'self'"},
  {key:"Referrer-Policy",value:"strict-origin-when-cross-origin"},
  {key:"Permissions-Policy",value:"camera=(), microphone=(), geolocation=()"},
 ]}, {source:"/:page(login|register|forgot-password|reset-password|verify-email)", headers:[
   {key:"X-Robots-Tag",value:"noindex, nofollow"},
 ]}]},
};
export default config;
