package server

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	"golang.org/x/crypto/bcrypt"
)

var (
	registeredID = regexp.MustCompile("^s_[A-Z2-7]{26}$")
	studentName  = regexp.MustCompile(`^[\p{L}][\p{L}\p{M} .'’-]*$`)
	rollNumber   = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9._/-]{0,62}[A-Za-z0-9])?$`)
	mailbox      = regexp.MustCompile(`^[a-z0-9_%+'-]+(\.[a-z0-9_%+'-]+)*$`)
	domain       = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$`)
)

func roleFor(user string) string {
	if registeredID.MatchString(user) {
		return "student"
	}
	return roles[user]
}

type registration struct {
	FullName  string `json:"fullName"`
	Email     string `json:"email"`
	StudentID string `json:"studentId"`
	Password  string `json:"password"`
}

func normalizedEmail(raw string) string {
	email := strings.TrimSpace(raw)
	if len(email) > 254 || !asciiOnly(email) {
		return ""
	}
	email = strings.ToLower(email)
	local, host, ok := strings.Cut(email, "@")
	if !ok || len(local) > 64 || !mailbox.MatchString(local) || !domain.MatchString(host) {
		return ""
	}
	return email
}

func asciiOnly(s string) bool {
	for _, r := range s {
		if r > 127 {
			return false
		}
	}
	return true
}

func validPassword(p string) bool {
	return len(p) <= 72 && utf8.RuneCountInString(strings.TrimSpace(p)) >= 8 && !strings.ContainsRune(p, utf8.RuneError)
}

func (in *registration) validate() string {
	in.FullName = strings.TrimSpace(in.FullName)
	in.Email = normalizedEmail(in.Email)
	in.StudentID = strings.TrimSpace(in.StudentID)
	switch {
	case utf8.RuneCountInString(in.FullName) > 100 || !studentName.MatchString(in.FullName):
		return "INVALID_NAME"
	case in.Email == "":
		return "INVALID_EMAIL"
	case !rollNumber.MatchString(in.StudentID):
		return "INVALID_STUDENT_ID"
	case !validPassword(in.Password):
		return "INVALID_PASSWORD"
	}
	in.StudentID = strings.ToUpper(in.StudentID)
	return ""
}

func indexKey(kind, normalized string) string {
	return fmt.Sprintf("%s#%x", kind, sha256.Sum256([]byte(normalized)))
}

func (f *fair) register(w http.ResponseWriter, r *http.Request) {
	var in struct {
		registration
		Code string `json:"code"`
	}
	if !parse(w, r, &in) {
		return
	}
	if code := in.validate(); code != "" {
		fail(w, 400, code)
		return
	}
	var proof challenge
	if f.codes.send != nil {
		var ok bool
		proof, ok = f.codes.claim(in.Email, "register", in.Code)
		if !ok {
			fail(w, 400, "INVALID_CODE")
			return
		}
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(in.Password), bcrypt.DefaultCost)
	if err != nil {
		if f.codes.send != nil {
			f.codes.release(in.Email, proof)
		}
		fail(w, 503, "UNAVAILABLE")
		return
	}
	id := "s_" + rand.Text()
	account := key(indexKey("EMAIL", in.Email))
	account["user"] = str(id)
	account["displayName"] = str(in.FullName)
	account["passwordHash"] = str(string(hash))
	writes := make([]types.TransactWriteItem, 0, 3)
	for _, row := range []item{account, key(indexKey("ROLL", in.StudentID)), key("USER#" + id)} {
		writes = append(writes, types.TransactWriteItem{Put: &types.Put{TableName: &f.accounts.table, Item: row, ConditionExpression: aws.String("attribute_not_exists(pk)")}})
	}
	_, err = f.accounts.db.TransactWriteItems(r.Context(), &dynamodb.TransactWriteItemsInput{TransactItems: writes})
	if err == nil {
		respond(w, 201, true)
		return
	}
	var canceled *types.TransactionCanceledException
	// A confirmed cancellation writes nothing. Ambiguous failures keep the code spent.
	if errors.As(err, &canceled) && f.codes.send != nil {
		f.codes.release(in.Email, proof)
	}
	if canceled != nil && len(canceled.CancellationReasons) == 3 {
		for _, reason := range canceled.CancellationReasons[:2] {
			if aws.ToString(reason.Code) == "ConditionalCheckFailed" {
				fail(w, 409, "ACCOUNT_EXISTS")
				return
			}
		}
	}
	fail(w, 503, "UNAVAILABLE")
}

// Only the configured demo accounts can authenticate as an operator.
// For missing email addresses still perform a bcrypt comparison.
func (f *fair) authenticate(ctx context.Context, staff bool, user, password string) (session, error) {
	if len(password) > 72 {
		return session{}, nil
	}
	hash, ok := f.passwords[user]
	if ok {
		if staff == (roles[user] == "canteen") && bcrypt.CompareHashAndPassword(hash, []byte(password)) == nil {
			return session{user: user}, nil
		}
		return session{}, nil
	}
	email := normalizedEmail(user)
	if staff || f.accounts == nil || email == "" {
		return session{}, nil
	}
	row, err := f.accounts.read(ctx, indexKey("EMAIL", email))
	if err != nil {
		return session{}, err
	}
	if row == nil {
		bcrypt.CompareHashAndPassword(f.passwords["canteen"], []byte(password))
		return session{}, nil
	}
	id := value(row, "user")
	if !registeredID.MatchString(id) || bcrypt.CompareHashAndPassword([]byte(value(row, "passwordHash")), []byte(password)) != nil {
		return session{}, nil
	}
	return session{user: id, displayName: value(row, "displayName")}, nil
}
