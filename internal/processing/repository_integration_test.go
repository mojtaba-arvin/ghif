package processing

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mojtaba-arvin/ghif/internal/database"
)

func processingTestDB(t *testing.T)(context.Context,*pgxpool.Pool){
	t.Helper()
	dsn:=os.Getenv("GHIF_TEST_DATABASE_URL")
	if dsn==""{t.Skip("PostgreSQL integration service is not configured")}
	ctx,cancel:=context.WithTimeout(context.Background(),60*time.Second)
	t.Cleanup(cancel)
	pool,err:=database.Open(ctx,dsn);if err!=nil{t.Fatal(err)}
	t.Cleanup(pool.Close)
	if err=database.MigrateUp(ctx,pool);err!=nil{t.Fatal(err)}
	return ctx,pool
}

func insertProcessingRecording(t *testing.T,ctx context.Context,pool *pgxpool.Pool,validationState string)(string){
	t.Helper()
	userID,err:=newUUID();if err!=nil{t.Fatal(err)}
	deviceID,err:=newUUID();if err!=nil{t.Fatal(err)}
	recordingID,err:=newUUID();if err!=nil{t.Fatal(err)}
	phone:="+1999"+strings.ReplaceAll(userID,"-","")[:10]
	if _,err=pool.Exec(ctx,"INSERT INTO users(id,phone_e164) VALUES($1,$2)",userID,phone);err!=nil{t.Fatal(err)}
	if _,err=pool.Exec(ctx,"INSERT INTO devices(id,user_id,client_device_id,display_name,platform) VALUES($1,$2,$3,'Processing test','other')",
		deviceID,userID,"processing-"+strings.ReplaceAll(deviceID,"-","")[:12]);err!=nil{t.Fatal(err)}
	if _,err=pool.Exec(ctx,`INSERT INTO recordings(id,user_id,device_id,status,content_type,expected_size,actual_size,expected_sha256,sha256_hex,object_key,duration_ms,uploaded_at)
		VALUES($1,$2,$3,'uploaded','audio/wav',60,60,$4,$4,$5,1,now())`,recordingID,userID,deviceID,
		"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","recordings/final/"+recordingID);err!=nil{t.Fatal(err)}
	if validationState!=""{
		if validationState=="accepted"{
			_,err=pool.Exec(ctx,`INSERT INTO recording_media_validations(recording_id,state,declared_content_type,declared_duration_ms,
				verified_content_type,container_format,codec,sample_rate,channels,bits_per_sample,verified_duration_ms,data_bytes,metadata_bytes)
				VALUES($1,'accepted','audio/wav',1,'audio/wav','riff-wav','pcm_s16le',8000,1,16,1,16,16)`,recordingID)
		}else{
			_,err=pool.Exec(ctx,`INSERT INTO recording_media_validations(recording_id,state,declared_content_type,declared_duration_ms,error_code)
				VALUES($1,'rejected','audio/wav',1,'unsupported_media')`,recordingID)
		}
		if err!=nil{t.Fatal(err)}
	}
	return recordingID
}

func TestProcessingRepositoryRequiresAcceptedValidationAndEnqueuesIdempotently(t *testing.T){
	ctx,pool:=processingTestDB(t)
	repository,err:=NewRepository(pool);if err!=nil{t.Fatal(err)}
	missing:=insertProcessingRecording(t,ctx,pool,"")
	if _,err=repository.Enqueue(ctx,missing,"speech-v1",5);!errors.Is(err,ErrNotEligible){t.Fatalf("missing validation: %v",err)}
	rejected:=insertProcessingRecording(t,ctx,pool,"rejected")
	if _,err=repository.Enqueue(ctx,rejected,"speech-v1",5);!errors.Is(err,ErrNotEligible){t.Fatalf("rejected validation: %v",err)}
	accepted:=insertProcessingRecording(t,ctx,pool,"accepted")
	first,err:=repository.Enqueue(ctx,accepted,"speech-v1",5);if err!=nil{t.Fatal(err)}
	second,err:=repository.Enqueue(ctx,accepted,"speech-v1",5);if err!=nil{t.Fatal(err)}
	if first.ID!=second.ID||first.IdempotencyKey!=second.IdempotencyKey||first.State!="queued"{t.Fatalf("enqueue was not idempotent: first=%+v second=%+v",first,second)}
	var outboxCount int
	if err=pool.QueryRow(ctx,"SELECT count(*) FROM processing_outbox WHERE job_id=$1",first.ID).Scan(&outboxCount);err!=nil{t.Fatal(err)}
	if outboxCount!=1{t.Fatalf("outbox rows=%d, want 1",outboxCount)}
}

func TestProcessingRepositoryLeasesPollAndCompletion(t *testing.T){
	ctx,pool:=processingTestDB(t)
	repository,err:=NewRepository(pool);if err!=nil{t.Fatal(err)}
	recordingID:=insertProcessingRecording(t,ctx,pool,"accepted")
	job,err:=repository.Enqueue(ctx,recordingID,"speech-v1",3);if err!=nil{t.Fatal(err)}
	claimed,err:=repository.ClaimNext(ctx,time.Minute);if err!=nil{t.Fatal(err)}
	if claimed.ID!=job.ID||claimed.Attempts!=1||claimed.State!="dispatching"||claimed.LeaseToken==""{t.Fatalf("unexpected claim: %+v",claimed)}
	sessionID,_:=newUUID();providerJobID,_:=newUUID()
	if err=repository.SaveProviderSession(ctx,claimed.ID,claimed.LeaseToken,sessionID);err!=nil{t.Fatal(err)}
	if err=repository.MarkProcessing(ctx,claimed.ID,claimed.LeaseToken,sessionID,providerJobID,0);err!=nil{t.Fatal(err)}
	if _,err=pool.Exec(ctx,"UPDATE processing_jobs SET next_attempt_at=now()-interval '1 second' WHERE id=$1",job.ID);err!=nil{t.Fatal(err)}
	poll,err:=repository.ClaimPollable(ctx,time.Minute);if err!=nil{t.Fatal(err)}
	if poll.ID!=job.ID||poll.State!="processing"||poll.LeaseToken==""{t.Fatalf("unexpected poll claim: %+v",poll)}
	if err=repository.MarkSucceeded(ctx,poll.ID,poll.LeaseToken);err!=nil{t.Fatal(err)}
	var state,outboxState string
	if err=pool.QueryRow(ctx,"SELECT state FROM processing_jobs WHERE id=$1",job.ID).Scan(&state);err!=nil{t.Fatal(err)}
	if err=pool.QueryRow(ctx,"SELECT state FROM processing_outbox WHERE job_id=$1",job.ID).Scan(&outboxState);err!=nil{t.Fatal(err)}
	if state!="succeeded"||outboxState!="completed"{t.Fatalf("job=%s outbox=%s",state,outboxState)}
}

func TestProcessingRepositoryFencesStaleLeaseAndBoundsRetries(t *testing.T){
	ctx,pool:=processingTestDB(t)
	repository,err:=NewRepository(pool);if err!=nil{t.Fatal(err)}
	staleRecording:=insertProcessingRecording(t,ctx,pool,"accepted")
	staleJob,err:=repository.Enqueue(ctx,staleRecording,"speech-v1",2);if err!=nil{t.Fatal(err)}
	first,err:=repository.ClaimNext(ctx,time.Minute);if err!=nil{t.Fatal(err)}
	if _,err=pool.Exec(ctx,`UPDATE processing_outbox SET lease_until=now()-interval '1 second' WHERE job_id=$1`,staleJob.ID);err!=nil{t.Fatal(err)}
	if _,err=pool.Exec(ctx,`UPDATE processing_jobs SET lease_until=now()-interval '1 second' WHERE id=$1`,staleJob.ID);err!=nil{t.Fatal(err)}
	second,err:=repository.ClaimNext(ctx,time.Minute);if err!=nil{t.Fatal(err)}
	if first.LeaseToken==second.LeaseToken{t.Fatal("stale worker lease token was reused")}
	sessionID,_:=newUUID()
	if err=repository.SaveProviderSession(ctx,staleJob.ID,first.LeaseToken,sessionID);!errors.Is(err,ErrLeaseLost){t.Fatalf("stale worker update: %v",err)}
	if _,err=repository.MarkFailure(ctx,staleJob.ID,second.LeaseToken,"temporary_error",true,0);err!=nil{t.Fatal(err)}

	retryRecording:=insertProcessingRecording(t,ctx,pool,"accepted")
	retryJob,err:=repository.Enqueue(ctx,retryRecording,"speech-v1",2);if err!=nil{t.Fatal(err)}
	one,err:=repository.ClaimNext(ctx,time.Minute);if err!=nil{t.Fatal(err)}
	if one.ID!=retryJob.ID{t.Fatalf("claimed %s, expected %s",one.ID,retryJob.ID)}
	state,err:=repository.MarkFailure(ctx,one.ID,one.LeaseToken,"temporary_error",true,0);if err!=nil{t.Fatal(err)}
	if state!="retryable_failure"{t.Fatalf("first failure state=%s",state)}
	two,err:=repository.ClaimNext(ctx,time.Minute);if err!=nil{t.Fatal(err)}
	state,err=repository.MarkFailure(ctx,two.ID,two.LeaseToken,"temporary_error",true,0);if err!=nil{t.Fatal(err)}
	if state!="terminal_failure"{t.Fatalf("retry budget did not terminate job: %s",state)}
}
