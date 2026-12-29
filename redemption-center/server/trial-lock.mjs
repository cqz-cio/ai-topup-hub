import {createConnection} from 'node:net'

// The socket accepts only the internal ID, product, provider and lease. Never
// grant the redemption service access to the shop database or pass secrets.
export function broker(path) {
  return req=>new Promise(resolve=>{
    const socket=createConnection({path})
    let reply=''
    const finish=status=>{socket.destroy();resolve(status)}
    socket.setTimeout(5000)
    socket.on('connect',()=>socket.write(JSON.stringify(req)+'\n'))
    socket.on('data',chunk=>{
      reply+=chunk
      if(reply.includes('\n')||reply.length>32)
        finish(['ok\n','conflict\n'].includes(reply)?reply.trim():'unavailable')
    })
    for(const event of ['error','timeout','close'])socket.on(event,()=>finish('unavailable'))
  })
}
