package historian

import (
	"context"
	"errors"
)

// Health executes only a bounded read-only metadata query; no connection
// information or server error is returned to API clients.
func (d *IoTDB) Health(ctx context.Context) error {
	if err := d.beginOp(); err != nil {
		return err
	}
	defer d.endOp()
	if err := ctx.Err(); err != nil {
		return err
	}
	session, err := d.pool.GetSession()
	if err != nil {
		return err
	}
	defer d.pool.PutBack(session)
	timeout := int64(2000)
	ds, err := session.ExecuteQueryStatement("SHOW VERSION", &timeout)
	if err != nil {
		return err
	}
	defer ds.Close()
	ok, err := ds.Next()
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("empty IoTDB version response")
	}
	return ctx.Err()
}
