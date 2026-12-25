"""Actual controlled-source handoff helper. Fixture profiles only."""
import json
import pathlib
import subprocess
import uuid

MARKER="JJ-NATIVE-HANDOFF-SOURCE"

def controlled_source(gateway,data,engine,lab,native,native_args,*,locked=False):
    args=[gateway,'-data',str(data),*native_args,'-handoff-source-engine',engine,'-handoff-source-native-id',native,'-handoff-source-lab-session',lab,'-handoff-confirm-controlled-store']
    run=subprocess.run(args,input=MARKER+'\n',text=True,encoding='utf8',errors='replace',capture_output=True,timeout=90)
    if locked:
        assert run.returncode!=0 and 'locked' in run.stderr, (run.returncode,run.stderr[:500])
        return
    assert run.returncode==0 and 'verified release recorded' in run.stdout,(run.returncode,run.stderr[:500],run.stdout[:500])
    # The local source CLI and its owned native subprocesses are now exited.
    proof=[json.loads(p.read_text(encoding='utf8')) for p in (pathlib.Path(data)/'handoff').glob('*.json')]
    row=next(x for x in proof if x['nativeId']==native and x['engine']==engine)
    assert row['labSessionId']==lab and row['sourceRequestId'] and row['sourcePid']>0

def verify_controlled_handoff(call,engine,lab,native,data):
    scope='jjremote-'+engine
    snap=call('GET',f'/sessions/{lab}/snapshot')
    matching=[a for a in snap['agents'] if a['nativeThreadId']==native and a['profileRef']==scope]
    assert len(matching)==1
    b=matching[0]
    cat=call('GET','/agents/'+engine+'/sessions?scope='+scope)
    row=next(x for x in cat['sessions'] if x['nativeThreadId']==native)
    assert row.get('handoffRequired') and row.get('handoffReady') and row.get('debugAvailable')
    host=call('GET','/host')['hostId']
    def connect(mode,code=201):
        return call('POST','/session-connections',{'hostId':host,'engine':engine,'profileScopeId':scope,'nativeSessionId':native,'labSessionId':lab,'mode':mode,'clientConnectionId':str(uuid.uuid4())},code)
    debugger=connect('debug')['connection']
    observers=[connect('observer')['connection'],connect('observer')['connection']]
    assert debugger['scope']['nativeSessionId']==native
    connect('debug',409)
    # Revoked/missing proof must fence even an already-established writer.
    proof=next(f for f in (pathlib.Path(data)/'handoff').glob('*.json') if json.loads(f.read_text(encoding='utf8'))['nativeId']==native)
    held=proof.with_suffix('.fixture-held')
    proof.rename(held)
    try:
        call('POST','/session-connections/'+debugger['connectionId']+'/messages',{'leaseId':debugger['leaseId'],'fence':debugger['fence'],'requestId':str(uuid.uuid4()),'text':'JJ-NATIVE-MUST-NOT-SEND'},403)
    finally:
        held.rename(proof)
    for c in observers:
        assert c['mode']=='observer' and c['scope']['nativeSessionId']==native
        items=call('GET','/session-connections/'+c['connectionId']+'/history')['items']
        assert any(x.get('text')==MARKER+'-PONG' for x in items)
        call('POST','/session-connections/'+c['connectionId']+'/release',{},204)
    call('POST','/session-connections/'+debugger['connectionId']+'/release',{},204)
    print('PASS controlled handoff: same existing native ID, local source process gone, one writer / two observers, lease release',flush=True)
    return b
