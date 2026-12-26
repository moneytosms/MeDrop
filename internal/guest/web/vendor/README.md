`noble-gcm.js` is AES-GCM from [@noble/ciphers](https://github.com/paulmillr/noble-ciphers) 2.5.0 (MIT, see `LICENSE.noble-ciphers`), bundled unchanged by esbuild 0.28.2. A phone page on plain HTTP has no `crypto.subtle`.

npm integrity of the source package:
`sha512-8GB6VZwFrAex77/Mu3UBHhoTKxod8lc0yXxoGyhhyp9uXDLBVE4LoIQCJyOcQInmU7s7GcT0jqa3Vm7aTu7Xww==`

To rebuild, in an empty folder:

```sh
npm install --ignore-scripts @noble/ciphers@2.5.0 esbuild@0.28.2
echo "export {gcm} from '@noble/ciphers/aes.js';" > entry.js
npx esbuild entry.js --bundle --minify --format=iife --global-name=noble --target=safari16 --legal-comments=inline --outfile=noble-gcm.js
```
