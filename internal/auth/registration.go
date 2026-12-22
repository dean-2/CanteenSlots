package auth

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

	"canteenslots/internal/httpapi"
	"canteenslots/internal/storage"
)

var (
	RegisteredID = regexp.MustCompile("^s_[A-Z2-7]{26}$")
	studentName  = regexp.MustCompile(`^[\p{L}][\p{L}\p{M} .'’-]*$`)
	rollNumber   = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9._/-]{0,62}[A-Za-z0-9])?$`)
	mailbox      = regexp.MustCompile(`^[a-z0-9_%+'-]+(\.[a-z0-9_%+'-]+)*$`)
	domain       = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$`)
)

func RoleFor(user string) string {
	if RegisteredID.MatchString(user) {
		return "student"
	}
	return roles[user]
}

type Registration struct {
	FullName  string `json:"fullName"`
	Email     string `json:"email"`
	StudentID string `json:"studentId"`
	Password  string `json:"password"`
}

func NormalizedEmail(raw string) string {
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

func ValidPassword(p string) bool {
	return len(p) <= 72 && utf8.RuneCountInString(strings.TrimSpace(p)) >= 8 && !strings.ContainsRune(p, utf8.RuneError)
}

func (in *Registration) validate() string {
	in.FullName = strings.TrimSpace(in.FullName)
	in.Email = NormalizedEmail(in.Email)
	in.StudentID = strings.TrimSpace(in.StudentID)
	switch {
	case utf8.RuneCountInString(in.FullName) > 100 || !studentName.MatchString(in.FullName):
		return "INVALID_NAME"
	case in.Email == "":
		return "INVALID_EMAIL"
	case !rollNumber.MatchString(in.StudentID):
		return "INVALID_STUDENT_ID"
	case !ValidPassword(in.Password):
		return "INVALID_PASSWORD"
	}
	in.StudentID = strings.ToUpper(in.StudentID)
	return ""
}

func IndexKey(kind, normalized string) string {
	return fmt.Sprintf("%s#%x", kind, sha256.Sum256([]byte(normalized)))
}

func Register(accounts *storage.Table, codes *Codes, w http.ResponseWriter, r *http.Request) {
	var in struct {
		Registration
		Code string `json:"code"`
	}
	if !httpapi.Parse(w, r, &in) {
		return
	}
	if code := in.validate(); code != "" {
		httpapi.Fail(w, 400, code)
		return
	}
	var proof challenge
	if codes.Send != nil {
		var ok bool
		proof, ok = codes.Claim(in.Email, "register", in.Code)
		if !ok {
			httpapi.Fail(w, 400, "INVALID_CODE")
			return
		}
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(in.Password), bcrypt.DefaultCost)
	if err != nil {
		if codes.Send != nil {
			codes.Release(in.Email, proof)
		}
		httpapi.Fail(w, 503, "UNAVAILABLE")
		return
	}
	id := "s_" + rand.Text()
	account := storage.Key(IndexKey("EMAIL", in.Email))
	account["user"] = storage.String(id)
	account["displayName"] = storage.String(in.FullName)
	account["passwordHash"] = storage.String(string(hash))
	writes := make([]types.TransactWriteItem, 0, 3)
	for _, row := range []storage.Item{account, storage.Key(IndexKey("ROLL", in.StudentID)), storage.Key("USER#" + id)} {
		writes = append(writes, types.TransactWriteItem{Put: &types.Put{TableName: &accounts.Name, Item: row, ConditionExpression: aws.String("attribute_not_exists(pk)")}})
	}
	_, err = accounts.DB.TransactWriteItems(r.Context(), &dynamodb.TransactWriteItemsInput{TransactItems: writes})
	if err == nil {
		httpapi.Respond(w, 201, true)
		return
	}
	var canceled *types.TransactionCanceledException
	// A confirmed cancellation writes nothing. Ambiguous failures keep the code spent.
	if errors.As(err, &canceled) && codes.Send != nil {
		codes.Release(in.Email, proof)
	}
	if canceled != nil && len(canceled.CancellationReasons) == 3 {
		for _, reason := range canceled.CancellationReasons[:2] {
			if aws.ToString(reason.Code) == "ConditionalCheckFailed" {
				httpapi.Fail(w, 409, "ACCOUNT_EXISTS")
				return
			}
		}
	}
	httpapi.Fail(w, 503, "UNAVAILABLE")
}

// Only the configured demo accounts can authenticate as an operator.
// For missing email addresses still perform a bcrypt comparison.
func Authenticate(ctx context.Context, accounts *storage.Table, passwords map[string][]byte, staff bool, user, password string) (Session, error) {
	if len(password) > 72 {
		return Session{}, nil
	}
	hash, ok := passwords[user]
	if ok {
		if staff == (roles[user] == "canteen") && bcrypt.CompareHashAndPassword(hash, []byte(password)) == nil {
			return Session{User: user}, nil
		}
		return Session{}, nil
	}
	email := NormalizedEmail(user)
	if staff || accounts == nil || email == "" {
		return Session{}, nil
	}
	row, err := accounts.Read(ctx, IndexKey("EMAIL", email))
	if err != nil {
		return Session{}, err
	}
	if row == nil {
		bcrypt.CompareHashAndPassword(passwords["canteen"], []byte(password))
		return Session{}, nil
	}
	id := storage.Value(row, "user")
	if !RegisteredID.MatchString(id) || bcrypt.CompareHashAndPassword([]byte(storage.Value(row, "passwordHash")), []byte(password)) != nil {
		return Session{}, nil
	}
	return Session{User: id, DisplayName: storage.Value(row, "displayName")}, nil
}
