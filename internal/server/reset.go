package server

import (
	"net/http"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"golang.org/x/crypto/bcrypt"

	"canteenslots/internal/auth"
	"canteenslots/internal/httpapi"
	"canteenslots/internal/storage"
)

func (f *fair) resetPassword(w http.ResponseWriter, r *http.Request) {
	var in struct{ Email, Code, Password string }
	if !httpapi.Parse(w, r, &in) {
		return
	}
	if !auth.ValidPassword(in.Password) {
		httpapi.Fail(w, 400, "INVALID_PASSWORD")
		return
	}
	email := auth.NormalizedEmail(in.Email)
	claimed, ok := f.codes.Claim(email, "reset", in.Code)
	if !ok {
		httpapi.Fail(w, 400, "INVALID_CODE")
		return
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(in.Password), bcrypt.DefaultCost)
	if err != nil {
		f.codes.Release(email, claimed)
		httpapi.Fail(w, 503, "RETRY_CODE")
		return
	}
	// Serialize credential replacement and session creation in this single process.
	f.credentials.Lock()
	defer f.credentials.Unlock()
	pk := auth.IndexKey("EMAIL", email)
	row, err := f.accounts.Read(r.Context(), pk)
	if err != nil {
		f.codes.Release(email, claimed)
		httpapi.Fail(w, 503, "RETRY_CODE")
		return
	}
	id := storage.Value(row, "user")
	if !auth.RegisteredID.MatchString(id) {
		httpapi.Fail(w, 400, "INVALID_CODE")
		return
	}
	_, err = f.accounts.DB.UpdateItem(r.Context(), &dynamodb.UpdateItemInput{
		TableName: &f.accounts.Name, Key: storage.Key(pk), UpdateExpression: aws.String("SET passwordHash = :new"),
		ConditionExpression: aws.String("passwordHash = :old"), ExpressionAttributeValues: storage.Item{":old": row["passwordHash"], ":new": storage.String(string(hash))},
	})
	// A lost database response may still have committed the change.
	f.mu.Lock()
	for token, s := range f.sessions {
		if s.User == id {
			delete(f.sessions, token)
			f.push.Remove(token)
		}
	}
	f.mu.Unlock()
	if err != nil {
		httpapi.Fail(w, 503, "UNAVAILABLE")
		return
	}
	httpapi.Respond(w, 200, true)
}
