"""Use the same compiled client test executable, no credentials or live model tests."""
from pathlib import Path
import subprocess,os,sys,json,concurrent.futures,math,re,time
D=Path(__file__).resolve().parent
exe=D/'rhyax.test.exe'
cwd=Path.cwd()/'cmd/rhyax'
env={k:v for k,v in os.environ.items() if not any(s in k.lower() for s in ('api_key','secret','token','live_model','gpt_key'))}
env['GOMAXPROCS']='3'
def attempt(tag,tests):
 pat='^('+'|'.join(tests)+')$'
 (D/(tag+'-suite.txt')).write_text(pat,'utf8')
 with (D/(tag+'.log')).open('wb')as out:
  proc=subprocess.run([exe,'-test.v','-test.count=1','-test.timeout=40m','-test.run',pat],cwd=cwd,env=env,stdout=out,stderr=subprocess.STDOUT)
 print(tag,len(tests),proc.returncode,flush=True)
 return proc.returncode
if __name__=='__main__':
 names=[n for n in subprocess.check_output([exe,'-test.list=^Test'],cwd=cwd,env=env,encoding='utf8').splitlines()if n.startswith('Test')]
 (D/'manifest-suite.txt').write_text('\n'.join(names),'utf8')
 if len(sys.argv)>1: sys.exit(attempt(sys.argv[1],sys.argv[2:]))

 tests=[n for n in names if re.match(r"Test(Coop|Contact|Chat|Delegat|TextBlock|Project|Acceptance|Plan.*Restar|Plan.*Resum|Swarm.*Restar|Swarm.*Recover)",n) and n!="TestContactDesktopFixture"]
 groups=[[],[],[],[]]
 load=[0.0]*4
 last={'TestChatOfflineAndReplay': 1.63, 'TestContactRestartPolling': 4.64, 'TestContactReboot': 4.23, 'TestCoopPolicies': 2.01, 'TestCoopPartitionAfterAcceptance': 51.9, 'TestCoopResumeDecisions': 0.94, 'TestCoopOutputVersionsReplayReceipts': 0.08, 'TestPlanRestartAfterLostReceipt': 11.58, 'TestChatPlanProjection': 2.13, 'TestChatMissingLegacyAttachment': 1.87, 'TestChatStagedFileResume': 1.2, 'TestContactInvitationClock': 0.13, 'TestContactOfflineReturn': 4.03, 'TestCoopBoundaryStorage': 0.04, 'TestCoopLifecycle': 44.57, 'TestCoopInlineCSV': 0.02, 'TestCoopEngineering': 12.31, 'TestCoopReconnectBoundGraph': 0.43, 'TestCoopShortWindowsReader': 0.1, 'TestCoopOutputVersions': 0.07, 'TestCoopDependencyReexport': 0.02, 'TestDelegationSkillGrant': 1.86, 'TestChatSyncPages': 2.33, 'TestChatMultiplePaths': 2.86, 'TestContactPendingRestart': 1.59, 'TestContactUpgrade': 30.09, 'TestContactLegacyLight': 1.57, 'TestCoopDependencyDisconnect': 1.0, 'TestTextBlockNeedsWorkerReceipt': 2.48, 'TestCoopDependencyAxonImport': 1.09, 'TestSwarmSharedReadRecovery': 13.69, 'TestChatAttachments': 2.36, 'TestChatHistory': 1.26, 'TestChatRetryAndProjection': 0.04, 'TestChatOwnerSync': 4.14, 'TestContactDelivery': 7.67, 'TestContactAnswer': 0.0, 'TestContactBoard': 1.88, 'TestCoopBoundaryDAG': 0.09, 'TestCoopSwarmProgress': 5.81, 'TestCoopReuseProvenance': 0.0, 'TestCoopRevisionBarrier': 0.0, 'TestCoopRestartRequiresConsent': 0.03, 'TestCoopProjectSeedValidation': 0.02, 'TestCoopRelay': 12.87, 'TestCoopRelayRefresh': 0.0, 'TestCoopRelayReceipts': 0.0, 'TestCoopFinalCheckpoint': 0.0, 'TestCoopHaltDoesNotLeakOriginErrors': 0.34, 'TestCoopSelectiveInvalidation': 14.3, 'TestCoopDependencyScope': 0.0, 'TestCoopOutputVersionsBundledRevision': 0.08, 'TestSwarmFirstRecovery': 10.7}
 for n in sorted(tests,key=lambda n:-last.get(n,3)):
  i=load.index(min(load));groups[i].append(n);load[i]+=last.get(n,3)
 with concurrent.futures.ThreadPoolExecutor(max_workers=len(groups))as pool:
  results=list(pool.map(lambda i:attempt("final-"+str(i),groups[i]),range(len(groups))))
 sys.exit(int(any(results)))
