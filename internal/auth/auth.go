package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Aftab700/knock/internal/db"
	"github.com/Aftab700/knock/internal/roles"
	"golang.org/x/crypto/bcrypt"
)

var ErrInvalidCredentials = errors.New("invalid username or password")
var ErrAdministratorProtected = errors.New("administrator accounts cannot be deleted")
var ErrInvalidUsername = errors.New("username must be 1–64 characters using only a-z, 0-9, periods, and hyphens")
var ErrInvalidFullName = errors.New("full name must be at most 200 characters")
var ErrInvalidTimeZone = errors.New("invalid time zone")
var ErrInvalidPassword = errors.New("password must be 12–72 bytes and include at least one uppercase letter, one lowercase letter, and one special character")
var ErrInvalidCurrentPassword = errors.New("current password is incorrect")

type Service struct{ Store *db.Store }

type User struct {
	ID                 int64  `json:"id"`
	Username           string `json:"username"`
	FullName           string `json:"full_name"`
	IsAdministrator    bool   `json:"is_administrator"`
	CanCreateZones     bool   `json:"can_create_zones"`
	CanManageTemplates bool   `json:"can_manage_templates"`
	TimeZone           string `json:"time_zone"`
	HasPhoto           bool   `json:"has_photo"`
	PhotoVersion       int64  `json:"photo_version"`
}

const userColumns = `id, username, full_name, is_administrator, can_create_zones, can_manage_templates, time_zone, photo_data IS NOT NULL, photo_version`

type scanner interface{ Scan(...any) error }

func scanUser(row scanner) (User, error) {
	var user User
	err := row.Scan(&user.ID, &user.Username, &user.FullName, &user.IsAdministrator, &user.CanCreateZones, &user.CanManageTemplates, &user.TimeZone, &user.HasPhoto, &user.PhotoVersion)
	return user, err
}

type Member struct {
	UserID             int64  `json:"user_id"`
	Username           string `json:"username"`
	FullName           string `json:"full_name"`
	Role               string `json:"role"`
	IsAdministrator    bool   `json:"is_administrator"`
	CanCreateZones     bool   `json:"can_create_zones"`
	CanManageTemplates bool   `json:"can_manage_templates"`
}

type ZoneMembership struct {
	ZoneID int64  `json:"zone_id"`
	UserID int64  `json:"user_id"`
	Role   string `json:"role"`
}

func ValidateUsername(username string) error {
	if len(username) == 0 || len(username) > 64 {
		return ErrInvalidUsername
	}
	for i := 0; i < len(username); i++ {
		c := username[i]
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '.' && c != '-' {
			return ErrInvalidUsername
		}
	}
	return nil
}

func NormalizeFullName(value string) (string, error) {
	name := strings.TrimSpace(value)
	if !utf8.ValidString(name) || strings.ContainsRune(name, '\x00') || utf8.RuneCountInString(name) > 200 {
		return "", ErrInvalidFullName
	}
	return name, nil
}

func validatePassword(password string) error {
	if len(password) < 12 || len(password) > 72 {
		return ErrInvalidPassword
	}
	var upper, lower, special bool
	for _, character := range password {
		upper = upper || unicode.Is(unicode.Lu, character)
		lower = lower || unicode.Is(unicode.Ll, character)
		special = special || unicode.IsPunct(character) || unicode.IsSymbol(character)
	}
	if !upper || !lower || !special {
		return ErrInvalidPassword
	}
	return nil
}

func ValidateTimeZone(value string) error {
	if value == "" {
		return nil
	}
	if value == "Local" || len(value) > 128 {
		return ErrInvalidTimeZone
	}
	if _, err := time.LoadLocation(value); err != nil {
		return ErrInvalidTimeZone
	}
	return nil
}

func (s *Service) Bootstrap(ctx context.Context, username, password string) error {
	var exists bool
	if err := s.Store.DB.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM users WHERE is_administrator)`).Scan(&exists); err != nil {
		return err
	}
	if exists {
		return nil
	}
	if username == "" || password == "" {
		return errors.New("KNOCK_ADMIN_USERNAME and KNOCK_ADMIN_PASSWORD are required for first startup")
	}
	_, err := s.createUser(ctx, username, "", password, true)
	if errors.Is(err, sql.ErrNoRows) {
		// Another instance may have bootstrapped while we hashed the password.
		if err := s.Store.DB.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM users WHERE is_administrator)`).Scan(&exists); err != nil {
			return err
		}
		if exists {
			return nil
		}
		return errors.New("bootstrap administrator username already exists")
	}
	return err
}

func (s *Service) createUser(ctx context.Context, username, fullName, password string, admin bool) (User, error) {
	var user User
	if err := ValidateUsername(username); err != nil {
		return user, err
	}
	fullName, err := NormalizeFullName(fullName)
	if err != nil {
		return user, err
	}
	if err := validatePassword(password); err != nil {
		return user, err
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return user, fmt.Errorf("hash password: %w", err)
	}
	query := `INSERT INTO users (username, full_name, password_hash, is_administrator) VALUES ($1, $2, $3, $4)`
	if admin {
		// Bootstrap handles both the singleton and username conflicts, including
		// concurrent instances using the same bootstrap username.
		query += ` ON CONFLICT DO NOTHING`
	}
	return scanUser(s.Store.DB.QueryRowContext(ctx, query+` RETURNING `+userColumns, username, fullName, hash, admin))
}

func (s *Service) CreateUser(ctx context.Context, username, fullName, password string) (User, error) {
	return s.createUser(ctx, username, fullName, password, false)
}

func (s *Service) ListUsers(ctx context.Context) ([]User, error) {
	rows, err := s.Store.DB.QueryContext(ctx, `SELECT `+userColumns+` FROM users ORDER BY username`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	users := make([]User, 0)
	for rows.Next() {
		user, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		users = append(users, user)
	}
	return users, rows.Err()
}

func (s *Service) UpdateUser(ctx context.Context, userID int64, fullName, username *string, canCreateZones, canManageTemplates *bool) (User, error) {
	var name, login sql.NullString
	var permission, templatesPermission sql.NullBool
	if canCreateZones != nil {
		permission = sql.NullBool{Bool: *canCreateZones, Valid: true}
	}
	if canManageTemplates != nil {
		templatesPermission = sql.NullBool{Bool: *canManageTemplates, Valid: true}
	}
	if fullName != nil {
		normalized, err := NormalizeFullName(*fullName)
		if err != nil {
			return User{}, err
		}
		name = sql.NullString{String: normalized, Valid: true}
	}
	if username != nil {
		if err := ValidateUsername(*username); err != nil {
			return User{}, err
		}
		login = sql.NullString{String: *username, Valid: true}
	}
	return scanUser(s.Store.DB.QueryRowContext(ctx, `UPDATE users SET full_name = COALESCE($2, full_name), username = COALESCE($3, username), can_create_zones = COALESCE($4, can_create_zones), can_manage_templates = COALESCE($5, can_manage_templates) WHERE id = $1 RETURNING `+userColumns, userID, name, login, permission, templatesPermission))
}

func (s *Service) UpdateOwnProfile(ctx context.Context, userID int64, fullName, timeZone string) (User, error) {
	name, err := NormalizeFullName(fullName)
	if err != nil {
		return User{}, err
	}
	if err := ValidateTimeZone(timeZone); err != nil {
		return User{}, err
	}
	return scanUser(s.Store.DB.QueryRowContext(ctx, `UPDATE users SET full_name = $2, time_zone = $3 WHERE id = $1 RETURNING `+userColumns, userID, name, timeZone))
}

func (s *Service) ChangePassword(ctx context.Context, userID int64, token, currentPassword, newPassword string) (err error) {
	if err := validatePassword(newPassword); err != nil {
		return err
	}
	tx, err := s.Store.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() {
		if rollbackErr := tx.Rollback(); rollbackErr != nil && !errors.Is(rollbackErr, sql.ErrTxDone) {
			err = errors.Join(err, fmt.Errorf("rollback password change: %w", rollbackErr))
		}
	}()
	var currentHash []byte
	if err = tx.QueryRowContext(ctx, `SELECT password_hash FROM users WHERE id = $1 FOR UPDATE`, userID).Scan(&currentHash); err != nil {
		return err
	}
	if bcrypt.CompareHashAndPassword(currentHash, []byte(currentPassword)) != nil {
		return ErrInvalidCurrentPassword
	}
	newHash, err := bcrypt.GenerateFromPassword([]byte(newPassword), bcrypt.DefaultCost)
	if err != nil {
		return fmt.Errorf("hash password: %w", err)
	}
	if _, err = tx.ExecContext(ctx, `UPDATE users SET password_hash = $2 WHERE id = $1`, userID, newHash); err != nil {
		return err
	}
	digest := sha256.Sum256([]byte(token))
	if _, err = tx.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = $1 AND token_hash <> $2`, userID, digest[:]); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Service) UpdatePhoto(ctx context.Context, userID int64, data []byte, contentType string) (User, error) {
	return scanUser(s.Store.DB.QueryRowContext(ctx, `UPDATE users SET photo_data = $2, photo_content_type = $3, photo_version = photo_version + 1 WHERE id = $1 RETURNING `+userColumns, userID, data, contentType))
}

func (s *Service) DeletePhoto(ctx context.Context, userID int64) (User, error) {
	return scanUser(s.Store.DB.QueryRowContext(ctx, `UPDATE users SET photo_data = NULL, photo_content_type = '', photo_version = photo_version + 1 WHERE id = $1 RETURNING `+userColumns, userID))
}

func (s *Service) Photo(ctx context.Context, userID int64) ([]byte, string, error) {
	var data []byte
	var contentType string
	err := s.Store.DB.QueryRowContext(ctx, `SELECT photo_data, photo_content_type FROM users WHERE id = $1 AND photo_data IS NOT NULL`, userID).Scan(&data, &contentType)
	return data, contentType, err
}

func (s *Service) DeleteUser(ctx context.Context, userID int64) error {
	var admin bool
	if err := s.Store.DB.QueryRowContext(ctx, `SELECT is_administrator FROM users WHERE id = $1`, userID).Scan(&admin); err != nil {
		return err
	}
	if admin {
		return ErrAdministratorProtected
	}
	result, err := s.Store.DB.ExecContext(ctx, `DELETE FROM users WHERE id = $1 AND is_administrator = false`, userID)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func (s *Service) ListZoneMemberships(ctx context.Context) ([]ZoneMembership, error) {
	rows, err := s.Store.DB.QueryContext(ctx, `SELECT m.zone_id, m.user_id, m.role FROM zone_members m JOIN zones z ON z.id = m.zone_id WHERE z.name <> z.apex ORDER BY m.zone_id, m.user_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	memberships := make([]ZoneMembership, 0)
	for rows.Next() {
		var membership ZoneMembership
		if err := rows.Scan(&membership.ZoneID, &membership.UserID, &membership.Role); err != nil {
			return nil, err
		}
		memberships = append(memberships, membership)
	}
	return memberships, rows.Err()
}

func (s *Service) FindUserByUsername(ctx context.Context, username string) (User, error) {
	var user User
	if err := ValidateUsername(username); err != nil {
		return user, err
	}
	return scanUser(s.Store.DB.QueryRowContext(ctx, `SELECT `+userColumns+` FROM users WHERE username = $1`, username))
}

func (s *Service) Login(ctx context.Context, username, password string) (User, string, error) {
	var user User
	var hash []byte
	if len(password) > 72 {
		return user, "", ErrInvalidCredentials
	}
	if err := ValidateUsername(username); err != nil {
		return user, "", ErrInvalidCredentials
	}
	err := s.Store.DB.QueryRowContext(ctx, `SELECT `+userColumns+`, password_hash FROM users WHERE username = $1`, username).
		Scan(&user.ID, &user.Username, &user.FullName, &user.IsAdministrator, &user.CanCreateZones, &user.CanManageTemplates, &user.TimeZone, &user.HasPhoto, &user.PhotoVersion, &hash)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, "", ErrInvalidCredentials
	}
	if err != nil {
		return User{}, "", err
	}
	if err := bcrypt.CompareHashAndPassword(hash, []byte(password)); err != nil {
		return User{}, "", ErrInvalidCredentials
	}
	var random [32]byte
	if _, err := rand.Read(random[:]); err != nil {
		return User{}, "", fmt.Errorf("create session token: %w", err)
	}
	token := base64.RawURLEncoding.EncodeToString(random[:])
	digest := sha256.Sum256([]byte(token))
	_, err = s.Store.DB.ExecContext(ctx, `INSERT INTO sessions (token_hash, user_id, expires_at) VALUES ($1, $2, $3)`, digest[:], user.ID, time.Now().Add(24*time.Hour))
	if err != nil {
		return User{}, "", err
	}
	return user, token, nil
}

func (s *Service) Session(ctx context.Context, token string) (User, error) {
	var user User
	if len(token) != 43 {
		return user, sql.ErrNoRows
	}
	digest := sha256.Sum256([]byte(token))
	err := s.Store.DB.QueryRowContext(ctx, `SELECT u.id, u.username, u.full_name, u.is_administrator, u.can_create_zones, u.can_manage_templates, u.time_zone, u.photo_data IS NOT NULL, u.photo_version FROM sessions s JOIN users u ON u.id = s.user_id WHERE s.token_hash = $1 AND s.expires_at > now()`, digest[:]).
		Scan(&user.ID, &user.Username, &user.FullName, &user.IsAdministrator, &user.CanCreateZones, &user.CanManageTemplates, &user.TimeZone, &user.HasPhoto, &user.PhotoVersion)
	return user, err
}

func (s *Service) Logout(ctx context.Context, token string) error {
	if len(token) != 43 {
		return nil
	}
	digest := sha256.Sum256([]byte(token))
	_, err := s.Store.DB.ExecContext(ctx, `DELETE FROM sessions WHERE token_hash = $1`, digest[:])
	return err
}

func (s *Service) Role(ctx context.Context, user User, zoneID int64) (string, error) {
	if user.IsAdministrator {
		return roles.Administrator, nil
	}
	var role string
	err := s.Store.DB.QueryRowContext(ctx, `SELECT role FROM zone_members WHERE zone_id = $1 AND user_id = $2`, zoneID, user.ID).Scan(&role)
	return role, err
}

func (s *Service) ListMembers(ctx context.Context, zoneID int64) ([]Member, error) {
	rows, err := s.Store.DB.QueryContext(ctx, `SELECT u.id, u.username, u.full_name, m.role, u.is_administrator, u.can_create_zones, u.can_manage_templates FROM zone_members m JOIN users u ON u.id = m.user_id WHERE m.zone_id = $1 ORDER BY u.username`, zoneID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	members := make([]Member, 0)
	for rows.Next() {
		var member Member
		if err := rows.Scan(&member.UserID, &member.Username, &member.FullName, &member.Role, &member.IsAdministrator, &member.CanCreateZones, &member.CanManageTemplates); err != nil {
			return nil, err
		}
		members = append(members, member)
	}
	return members, rows.Err()
}

func (s *Service) SetMember(ctx context.Context, zoneID, userID int64, role string) error {
	if !roles.ValidZoneRole(role) {
		return fmt.Errorf("invalid role %q", role)
	}
	_, err := s.Store.DB.ExecContext(ctx, `INSERT INTO zone_members (zone_id, user_id, role) VALUES ($1, $2, $3) ON CONFLICT (zone_id, user_id) DO UPDATE SET role = excluded.role`, zoneID, userID, role)
	return err
}

func (s *Service) DeleteMember(ctx context.Context, zoneID, userID int64) error {
	result, err := s.Store.DB.ExecContext(ctx, `DELETE FROM zone_members WHERE zone_id = $1 AND user_id = $2`, zoneID, userID)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count == 0 {
		return sql.ErrNoRows
	}
	return nil
}
