// A broken, offline payment reconciliation package. The runtime sees the
// same files a developer would receive. No model or timer is mocked here.
export const source = `package ledger

import (
 "encoding/csv"
 "fmt"
 "io"
 "sort"
 "strings"
)

type Balance struct {
 Account string
 Cents int64
 Count int
}

func Summarize(input string) ([]Balance,error) {
 reader:=csv.NewReader(strings.NewReader(input))
 reader.FieldsPerRecord=4
 seen:=map[string]string{}
 balances:=map[string]Balance{}
 for {
  row,err:=reader.Read()
  if err==io.EOF{break}
  if err!=nil{return nil,err}
  id,account,kind:=row[0],row[1],row[2]
  if id==""||account==""{return nil,fmt.Errorf("blank key")}
  value,err:=parseCents(row[3])
  if err!=nil{return nil,err}
  if kind!="charge"&&kind!="refund"{return nil,fmt.Errorf("bad event")}
  if kind=="refund"{value=-value}
  fingerprint:=fmt.Sprintf("%q/%d",account,value)
  if _,ok:=seen[id]; ok{continue}
  seen[id]=fingerprint
  b:=balances[account]
  b.Account=account
  b.Cents+=value
  b.Count++
  balances[account]=b
 }
 result:=make([]Balance,0,len(balances))
 for _,v:=range balances{result=append(result,v)}
 sort.Slice(result,func(i,j int)bool{return result[i].Account>result[j].Account})
 return result,nil
}
`
export const tests = String.raw`package ledger

import("testing";"reflect")

func expect(t *testing.T,data string,want []Balance){
 t.Helper()
 got,err:=Summarize(data)
 if err!=nil||!reflect.DeepEqual(got,want){t.Fatalf("got %+v err=%v want %+v",got,err,want)}
}
func reject(t *testing.T,data string){
 t.Helper()
 if got,err:=Summarize(data); err==nil||got!=nil{t.Fatalf("expected atomic failure, got %+v err=%v",got,err)}
}
func TestEmpty(t *testing.T){expect(t,"",[]Balance{})}
func TestMoney(t *testing.T){expect(t,"1,a,charge,0.10\n2,a,charge,0.20\n3,a,refund,0.01",[]Balance{{"a",29,3}})}
func TestRefund(t *testing.T){expect(t,"1,a,refund,10.15",[]Balance{{"a",-1015,1}})}
func TestSorted(t *testing.T){expect(t,"1,Z,charge,1.00\n2,A,charge,2.00",[]Balance{{"A",200,1},{"Z",100,1}})}
func TestQuotedCSV(t *testing.T){expect(t,"1,\"P,Q\",charge,12.30\r\n2,\"P,Q\",refund,10.00\r\n",[]Balance{{"P,Q",230,2}})}
func TestRetryOnce(t *testing.T){expect(t,"1,A,charge,1.00\n1,A,charge,1.00",[]Balance{{"A",100,1}})}
func TestConflict(t *testing.T){
 for _,row:=range []string{"1,A,refund,1.00","1,B,charge,1.00","1,A,charge,1.01"}{reject(t,"1,A,charge,1.00\n"+row)}
}
func TestStrictMoney(t *testing.T){
 for _,s:=range []string{"1.1","-1.00","+1.00","0.00","1.011","1e2"," 3.00","1.","1","2.3x","92233720368547758.08"}{reject(t,"1,A,charge,"+s)}
}
func TestInvalid(t *testing.T){
 for _,s:=range []string{"1,A,x,1.00","1,,charge,1.00",",A,refund,1.00","1,A,charge"}{reject(t,s)}
}
func TestExactLimit(t *testing.T){expect(t,"1,A,charge,92233720368547758.07",[]Balance{{"A",9223372036854775807,1}})}
func TestSumOverflow(t *testing.T){
 reject(t,"1,A,charge,92233720368547758.07\n2,A,charge,0.01")
 reject(t,"1,A,refund,92233720368547758.07\n2,A,refund,0.02")
}
func TestNoPartialResult(t *testing.T){reject(t,"1,A,charge,1.00\n2,A,charge,bad")}
`
export const goal =
  "每隔1分钟持续推进支付流水对账修复，Go 自动验收[ledger]，最多5轮。第一轮仅恢复编译，在 ledger/money.go 新建 parseCents(string) (int64,error)，金额为正数、十进制纯数字、恰好两位小数，精确到分并检查 int64 溢出，第一轮不要改 ledger.go。后续按实际失败用例修复 Summarize，四列 CSV 含交易编号、账户、charge 或 refund、金额，支持引号与 CRLF，同编号重试幂等但内容冲突要报错，按账户升序输出净额与笔数，累计溢出或非法行均整批返回 nil 和错误。请使用 edit_file 小范围修复，保留原测试，禁止执行命令，运行时自动验收，满足需求后结束。"
