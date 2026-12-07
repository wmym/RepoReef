#!/bin/bash
echo '=== get_file via Whole option ==='
curl -s -m 20 -X POST http://localhost:6070/api/search \
  -H 'Content-Type: application/json' \
  -d '{"q":"repo:^bevyengine__bevy$ file:^Cargo.toml$","opts":{"Whole":true,"MaxDocDisplayCount":1}}' \
  | python3 -c "
import json,sys,base64
d=json.load(sys.stdin)
files=d['Result']['Files']
print('files:',len(files))
if files:
    f=files[0]
    print('file:',f['FileName'],'repo:',f['Repository'])
    c=f.get('Content')
    print('Content type:',type(c).__name__)
    if c:
        print('content head:',base64.b64decode(c)[:120])
"
