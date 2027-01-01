# A phone far away: 8 Mbps in all, 120 ms round trips, and new connections take three of them. 8766 -> 8765
import asyncio, time
RATE=1_000_000; free=0.0
async def pace(n):
    global free
    now=time.time(); free=max(free,now)+n/RATE
    if free>now: await asyncio.sleep(free-now)
async def pipe(r,w,down):
    try:
        while (d:=await r.read(16384)):
            if down: await pace(len(d))
            else: await asyncio.sleep(.12)
            w.write(d); await w.drain()
    except Exception: pass
    finally: w.close()
async def serve(r,w):
    await asyncio.sleep(.36)
    try: a,b=await asyncio.open_connection('127.0.0.1',8765)
    except Exception: return w.close()
    await asyncio.gather(pipe(r,b,False),pipe(a,w,True))
async def main():
    async with await asyncio.start_server(serve,'127.0.0.1',8766) as s: await s.serve_forever()
asyncio.run(main())
